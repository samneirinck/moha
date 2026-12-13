package moha

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"moha/internal/jsonvalue"
)

const vacuumAppSetting = "app_setting"

type settingChoice struct {
	label string
	value int
}
type appSetting struct {
	key, name string
	property  propertyKey
	options   []settingChoice // nil = on/off switch
}

// V50 app settings with known write values. Do not put generic MIOT writes,
// map settings, or coupled/feature-gated accessories in this table.
var v50AppSettings = []appSetting{
	{"child_lock", "Child lock", propertyKey{4, 27}, nil},
	{"customized_cleaning", "Customized room cleaning", propertyKey{4, 26}, nil},
	{"carpet_boost", "Carpet boost", propertyKey{4, 12}, nil},
	{"clean_carpets_first", "Clean carpets first", propertyKey{28, 2}, nil},
	{"auto_add_detergent", "Automatic detergent", propertyKey{4, 37}, nil},
	{"smart_mop_washing", "Smart mop washing", propertyKey{28, 22}, nil},
	{"dust_bag_drying", "Automatic dust bag drying", propertyKey{28, 48}, nil},
	{"dnd_pause_resume", "DND: Prevent cleaning from resuming", propertyKey{28, 14}, nil},
	{"dnd_disable_auto_empty", "DND: Disable auto-empty", propertyKey{28, 15}, nil},
	{"dnd_reduce_volume", "DND: Reduce volume", propertyKey{28, 16}, nil},
	{"dnd", "Do not disturb (first period)", propertyKey{5, 4}, nil},
	{"cleangenius", "CleanGenius", propertyKey{4, 50}, []settingChoice{{"Off", 0}, {"Routine cleaning", 1}, {"Deep cleaning", 2}}},
	{"mop_wetness", "Mop wetness", propertyKey{28, 1}, []settingChoice{{"Slightly dry", 5}, {"Moist", 16}, {"Wet", 27}}},
	{"drying_time", "Mop drying duration", propertyKey{4, 40}, []settingChoice{{"1 hour", 1}, {"2 hours", 2}, {"3 hours", 3}, {"4 hours", 4}}},
	{"battery_charge_limit", "Battery charge limit", propertyKey{28, 47}, []settingChoice{{"80%", 80}, {"90%", 90}, {"100%", 100}}},
}

func (s appSetting) suffix() string { return "/settings/" + s.key + "/set" }
func (s appSetting) discovery(robotID string) (string, map[string]any) {
	attrs := map[string]any{"name": s.name, "entity_category": "config", "command_topic": robotTopicPrefix + robotID + s.suffix(), "retain": false, "optimistic": false}
	if s.options == nil {
		attrs["payload_on"] = "ON"
		attrs["payload_off"] = "OFF"
		return "switch", attrs
	}
	labels := make([]string, 0, len(s.options))
	for _, o := range s.options {
		labels = append(labels, o.label)
	}
	attrs["options"] = labels
	return "select", attrs
}

func (profile robotProfile) appSettingTarget(topic string, payload []byte, retained bool) (string, vacuumCommand) {
	if retained || len(payload) > 32 {
		return "", vacuumCommand{}
	}
	rest, prefix := strings.CutPrefix(topic, robotTopicPrefix)
	robotID, path, cut := strings.Cut(rest, "/settings/")
	key, suffix := strings.CutSuffix(path, "/set")
	if !prefix || !cut || !suffix || !robotIDPattern.MatchString(robotID) {
		return "", vacuumCommand{}
	}
	i := slices.IndexFunc(profile.settings, func(s appSetting) bool { return s.key == key })
	if i < 0 {
		return "", vacuumCommand{}
	}
	a := profile.settings[i]
	cmd := vacuumCommand{commandName: vacuumAppSetting, setting: i}
	if a.options == nil {
		switch string(payload) {
		case "ON":
			cmd.level = 1
		case "OFF":
		default:
			return "", vacuumCommand{}
		}
		return robotID, cmd
	}
	for _, o := range a.options {
		if o.label == string(payload) {
			cmd.level = o.value
			return robotID, cmd
		}
	}
	return "", vacuumCommand{}
}

// Some scalar switches report booleans, others use protocol 0/1. The write
// uses the type observed during the same fresh read, never a default.
func appSettingSwitch(raw json.RawMessage) (int, bool) {
	switch string(raw) {
	case "true":
		return 1, true
	case "false":
		return 0, true
	}
	n, ok := jsonvalue.Int(raw)
	return n, ok && (n == 0 || n == 1)
}

func unwrapSettingJSON(raw json.RawMessage) json.RawMessage {
	var encoded string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &encoded) == nil {
		return json.RawMessage(encoded)
	}
	return raw
}

func smartHostMode(raw json.RawMessage) (int, bool) {
	var pairs []struct {
		Key   string `json:"k"`
		Value *int   `json:"v"`
	}
	if json.Unmarshal(unwrapSettingJSON(raw), &pairs) != nil {
		return 0, false
	}
	for _, item := range pairs {
		if item.Key == "SmartHost" && item.Value != nil {
			return *item.Value, true
		}
	}
	return 0, false
}

func dndSetting(raw json.RawMessage) ([]map[string]json.RawMessage, bool) {
	var entries []map[string]json.RawMessage
	if json.Unmarshal(unwrapSettingJSON(raw), &entries) != nil || len(entries) == 0 || len(entries) > 32 {
		return nil, false
	}
	ids := make(map[int]bool, len(entries))
	for _, entry := range entries {
		id, ok := jsonvalue.Int(entry["id"])
		if !ok || ids[id] {
			return nil, false
		}
		ids[id] = true
		var enabled *bool
		var start, end string
		if json.Unmarshal(entry["en"], &enabled) != nil || enabled == nil || json.Unmarshal(entry["st"], &start) != nil || json.Unmarshal(entry["et"], &end) != nil || start == end {
			return nil, false
		}
		for _, v := range []string{start, end} {
			if _, err := time.Parse("15:04", v); err != nil || len(v) != 5 {
				return nil, false
			}
		}
	}
	return entries, true
}

func (s appSetting) value(raw json.RawMessage) (string, bool) {
	if s.options == nil {
		n := 0
		if s.key == "dnd" {
			entries, ok := dndSetting(raw)
			if !ok {
				return "", false
			}
			if string(entries[0]["en"]) == "true" {
				n = 1
			}
		} else {
			v, ok := appSettingSwitch(raw)
			if !ok {
				return "", false
			}
			n = v
		}
		if n == 1 {
			return "ON", true
		}
		return "OFF", true
	}
	var n int
	var ok bool
	if s.key == "cleangenius" {
		n, ok = smartHostMode(raw)
	} else {
		n, ok = jsonvalue.Int(raw)
	}
	if !ok {
		return "", false
	}
	if s.key == "mop_wetness" {
		if n < 1 || n > 32 {
			return "", false
		}
		switch {
		case n < 6:
			n = 5
		case n > 26:
			n = 27
		default:
			n = 16
		}
	}
	for _, o := range s.options {
		if o.value == n {
			return o.label, true
		}
	}
	return "", false
}

func (s appSetting) readKeys() []propertyKey {
	keys := []propertyKey{s.property, {4, 7}}
	switch s.key {
	case "customized_cleaning":
		keys = append(keys, propertyKey{4, 50})
	case "mop_wetness":
		keys = append(keys, cleaningGroupKey, propertyKey{4, 26}, propertyKey{4, 50})
	case "drying_time":
		keys = append(keys, propertyKey{28, 27})
	}
	return keys
}

func appSettingValue(s appSetting, robotID string, raw json.RawMessage, level int) (any, error) {
	if s.options == nil && level != 0 && level != 1 || s.options != nil && !slices.ContainsFunc(s.options, func(o settingChoice) bool { return o.value == level }) {
		return nil, errors.New("unsupported option")
	}
	var fields []robotPropertyValue
	if json.Unmarshal(raw, &fields) != nil {
		return nil, errors.New("could not read current settings")
	}
	values := make(map[propertyKey]json.RawMessage)
	for _, f := range fields {
		if f.Code != nil && *f.Code == 0 && (f.RobotID == "" || string(f.RobotID) == robotID) {
			values[f.propertyKey] = f.Value
		}
	}
	before := values[s.property]
	if _, ok := s.value(before); !ok {
		return nil, errors.New("this option is unavailable: robot did not report a supported value")
	}
	if n, ok := jsonvalue.Int(values[propertyKey{4, 7}]); !ok || n != 0 {
		return nil, errors.New("change this setting only when no task is active")
	}
	switch s.key {
	case "mop_wetness", "customized_cleaning":
		smart, ok := smartHostMode(values[propertyKey{4, 50}])
		if !ok || smart != 0 {
			return nil, errors.New("turn off CleanGenius before changing this option")
		}
		if s.key == "mop_wetness" {
			group, ok := decodeCleaningGroup(values[cleaningGroupKey])
			custom, known := appSettingSwitch(values[propertyKey{4, 26}])
			if !ok || group&3 == 2 || !known || custom != 0 {
				return nil, errors.New("mop wetness needs a mopping mode and customized room cleaning off")
			}
		}
	case "drying_time":
		if n, ok := appSettingSwitch(values[propertyKey{28, 27}]); !ok || n != 0 {
			return nil, errors.New("drying duration requires silent drying off")
		}
	case "cleangenius":
		// 4.50 expects only a single-key delta, not the readback list.
		encoded, err := json.Marshal(struct {
			Key   string `json:"k"`
			Value int    `json:"v"`
		}{"SmartHost", level})
		return string(encoded), err
	case "dnd":
		tasks, ok := dndSetting(before)
		if !ok {
			return nil, errors.New("configure a DND period before enabling it")
		}
		tasks[0]["en"], _ = json.Marshal(level == 1)
		encoded, err := json.Marshal(tasks)
		return string(encoded), err
	}
	if s.options == nil && (string(before) == "true" || string(before) == "false") {
		return level == 1, nil
	}
	return level, nil
}

func (robot robotIdentity) setAppSetting(ctx context.Context, cfg config, cmd vacuumCommand) (publication, error) {
	settings := robot.profile().settings
	if cmd.setting < 0 || cmd.setting >= len(settings) {
		return publication{}, errors.New("unknown app setting")
	}
	s := settings[cmd.setting]
	raw, err := readMOVAProperties(ctx, cfg, s.readKeys())
	if raw == nil && err != nil {
		return publication{}, err
	}
	value, err := appSettingValue(s, cfg.RobotID, raw, cmd.level)
	if err != nil {
		return publication{}, err
	}
	return robot.writeVacuumProperty(ctx, cfg, s.property, value, s.key)
}
