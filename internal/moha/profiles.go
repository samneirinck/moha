package moha

// A profile adds verified features to the common behavior for a robot kind.
// Exact model matches only. The zero value enables no extra reads or writes.
// Treat the tables as immutable: MQTT workers share them.
type robotProfile struct {
	sensors              []scalarSensor
	labels               map[string]codeLabels
	settings             []appSetting
	vacuumEntityControls bool // actions and fan speed (4.4)
	maps                 bool // saved/live maps, uploads and map-dependent commands
	speakerVolume        bool // 7.1, range 1–100
	packedCleaningMode   bool // low two bits of 4.23
	mopPadAttachment     bool // 4.53, zero means attached
}

var robotProfiles = map[string]robotProfile{
	v50Model: {
		sensors:              v50Sensors,
		labels:               v50Labels,
		settings:             v50AppSettings,
		vacuumEntityControls: true,
		maps:                 true,
		speakerVolume:        true,
		packedCleaningMode:   true,
		mopPadAttachment:     true,
	},
}

func (r robotIdentity) profile() robotProfile { return robotProfiles[r.model] }
