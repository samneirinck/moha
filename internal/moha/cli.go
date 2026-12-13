package moha

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// RunCLI dispatches service startup and one-shot commands.
func RunCLI(ctx context.Context, args []string, out, stderr io.Writer) error {
	switch {
	case len(args) == 0 || (len(args) == 1 && args[0] == "serve"):
		return runService(ctx)
	case args[0] == "serve":
		return errors.New("usage: moha serve (no arguments)")
	}

	flags := flag.NewFlagSet("moha", flag.ContinueOnError)
	flags.SetOutput(stderr)
	robotID := flags.String("device", "", "numeric robot ID (defaults to MOVA_DEVICE_ID or saved config)")
	timeout := flags.Duration("timeout", movaCommandTimeout, "total command timeout (request-map defaults to 25s)")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: moha [--device ROBOT_ID] [--timeout 8s] get [audio-diagnostics | SIID.PIID ...]")
		fmt.Fprintln(stderr, "       moha [--device ROBOT_ID] [--timeout DURATION] action {find-robot|play-test-sound|request-map|request-saved-map}")
		fmt.Fprintln(stderr, "       moha [serve]   (start the Home Assistant service; default with no arguments)")
		fmt.Fprintln(stderr, "       properties is an alias for get")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if len(args) == 1 && args[0] == "help" {
		flags.Usage()
		return nil
	}
	if len(args) == 2 && args[0] == "action" && args[1] == requestMapAction {
		supplied := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "timeout" {
				supplied = true
			}
		})
		if !supplied {
			*timeout = mapCommandTimeout
		}
	}
	if *timeout <= 0 {
		return errors.New("--timeout must be positive")
	}
	command, err := parseCLICommand(args)
	if err != nil {
		return err
	}
	if *robotID == "" {
		*robotID = os.Getenv("MOVA_DEVICE_ID")
	}
	cfg, err := loadConfig(envOr("MOHA_CONFIG", "config.json"), config{
		MQTTURL: os.Getenv("MQTT_URL"), RobotID: *robotID,
	})
	if err != nil {
		return err
	}
	if cfg.RobotID == "" {
		return errors.New("select a robot with --device ROBOT_ID or MOVA_DEVICE_ID")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	result, err := command(ctx, cfg)
	if len(result) != 0 {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return errors.Join(err, enc.Encode(result))
	}
	return err
}

type cliCommand func(context.Context, config) (json.RawMessage, error)

func parseCLICommand(args []string) (cliCommand, error) {
	if len(args) == 0 {
		return nil, errors.New("expected get or action (see --help)")
	}
	switch args[0] {
	case "get", "properties":
		keys, err := parsePropertyKeys(args[1:])
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, cfg config) (json.RawMessage, error) {
			return readMOVAProperties(ctx, cfg, keys)
		}, nil
	case "action":
		if len(args) == 2 {
			switch args[1] {
			case findRobotAction:
				return findRobot, nil
			case playTestSoundAction:
				return playTestSound, nil
			case requestMapAction:
				return requestMap, nil
			case requestSavedMapAction:
				return requestSavedMap, nil
			}
		}
		return nil, errors.New("usage: moha [options] action {find-robot|play-test-sound|request-map|request-saved-map} (no action arguments)")
	case "set":
		return nil, errors.New("no writable properties are exposed yet")
	default:
		return nil, fmt.Errorf("unknown command %q (see --help)", args[0])
	}
}

func parsePropertyKeys(args []string) ([]propertyKey, error) {
	if len(args) == 0 {
		return []propertyKey{{2, 1}, {2, 2}, {3, 1}, {3, 2}, {4, 7}}, nil
	}
	if len(args) == 1 && args[0] == "audio-diagnostics" {
		// State, fault, DND switch and schedules, volume, voice pack and change status, timezone, DND volume reduction.
		return []propertyKey{{2, 1}, {2, 2}, {5, 1}, {5, 4}, {7, 1}, {7, 2}, {7, 3}, {8, 1}, {28, 16}}, nil
	}
	if len(args) > 12 {
		return nil, errors.New("read at most 12 properties per command")
	}
	keys := make([]propertyKey, 0, len(args))
	for _, arg := range args {
		s, p, ok := strings.Cut(arg, ".")
		siid, sErr := strconv.ParseUint(s, 10, 16)
		piid, pErr := strconv.ParseUint(p, 10, 16)
		if !ok || sErr != nil || pErr != nil || siid == 0 || piid == 0 {
			return nil, fmt.Errorf("invalid property %q: expected SIID.PIID (e.g. 3.1)", arg)
		}
		keys = append(keys, propertyKey{uint16(siid), uint16(piid)})
	}
	return keys, nil
}
