package appautoupdate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBazaarManual(t *testing.T) {
	const group = "[io/github/kolunmi/Bazaar]\n"
	for _, tc := range []struct {
		name, text    string
		want, wantErr bool
	}{
		{name: "no file"},
		{name: "no group", text: "[another]\nauto-update=false\n"},
		{name: "no key", text: group + "other=false\n"},
		{name: "explicit off", text: group + "auto-update=false\n", want: true},
		{name: "Bazaar automatic", text: group + "auto-update=true\n"},
		{name: "last key wins", text: group + "auto-update=true\n" + group + "auto-update=false\n", want: true},
		{name: "invalid boolean", text: group + "auto-update=perhaps\n", wantErr: true},
		{name: "invalid file", text: "invalid line\n" + group + "auto-update=false\n", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "keyfile")
			if tc.text != "" {
				if err := os.WriteFile(path, []byte(tc.text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := readManual(path)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("readManual = %v, %v; want %v, error=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func timerProperties(load, active, files string) string {
	return fmt.Sprintf("LoadState=%s\nActiveState=%s\nUnitFileState=%s\n", load, active, files)
}

func TestReadAutomaticUpdateState(t *testing.T) {
	failed := errors.New("could not read")
	for _, tc := range []struct {
		name, show        string
		missing, manual   bool
		busErr, manualErr error
		want              State
	}{
		{name: "untouched", show: timerProperties("loaded", "active", "static"), want: On},
		{name: "stopped", show: timerProperties("loaded", "inactive", "static"), want: Off},
		{name: "masked", show: timerProperties("masked", "inactive", "masked"), want: Off},
		{name: "runtime mask", show: timerProperties("masked", "inactive", "masked-runtime"), want: Off},
		{name: "manual", show: timerProperties("loaded", "active", "static"), manual: true, want: Off},
		{name: "unsupported image", missing: true, want: Unavailable},
		{name: "unit missing in manager", show: timerProperties("not-found", "inactive", ""), want: Unavailable},
		{name: "unreadable preference", show: timerProperties("loaded", "active", "static"), manualErr: failed, want: Unknown},
		{name: "unreadable bus", busErr: failed, want: Unknown},
		{name: "unrecognized response", show: "other=unknown", want: Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := backend{
				installed: func() (bool, error) { return !tc.missing, nil },
				systemctl: func(args ...string) (string, error) {
					if tc.missing || strings.Join(args, " ") != "show --property=LoadState,ActiveState,UnitFileState -- snow-flatpak-update.timer" {
						t.Fatalf("unexpected command %v", args)
					}
					return tc.show, tc.busErr
				},
				manual: func() (bool, error) { return tc.manual, tc.manualErr },
			}
			got, err := b.read()
			if got != tc.want || (err != nil) != (tc.want == Unknown) {
				t.Fatalf("read = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestSetAutomaticUpdatesReadsBackActualState(t *testing.T) {
	const unset = "unmask -- snow-flatpak-update.timer"
	const unsetRuntime = "unmask --runtime -- snow-flatpak-update.timer"
	const start = "start -- snow-flatpak-update.timer"
	const mask = "mask --now -- snow-flatpak-update.timer"
	const reset = "reset Bazaar key"
	enabled := timerProperties("loaded", "active", "static")
	masked := timerProperties("masked", "inactive", "masked")
	for _, tc := range []struct {
		name, before, after, fail string
		on, manual                bool
		want                      State
		commands                  []string
	}{
		{name: "persistent off", before: enabled, after: masked, want: Off, commands: []string{mask}},
		{name: "unmask and start", before: masked, after: enabled, on: true, want: On, commands: []string{unset, unsetRuntime, start}},
		{name: "clear saved Manual", before: enabled, after: enabled, on: true, manual: true, want: On, commands: []string{start, reset}},
		{name: "clear saved Manual and unmask", before: masked, after: enabled, on: true, manual: true, want: On, commands: []string{unset, unsetRuntime, start, reset}},
		{name: "failed reset", before: enabled, after: enabled, fail: reset, on: true, manual: true, want: Off, commands: []string{start, reset}},
		{name: "failed mask", before: enabled, after: enabled, fail: mask, want: On, commands: []string{mask}},
		{name: "command succeeded but setting not saved", before: enabled, after: enabled, want: On, commands: []string{mask}},
		{name: "timer stopped but no persistent mask", before: enabled, after: timerProperties("loaded", "inactive", "static"), want: Off, commands: []string{mask}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manual, shows := tc.manual, 0
			var commands []string
			b := backend{
				installed: func() (bool, error) { return true, nil },
				systemctl: func(args ...string) (string, error) {
					if args[0] == "show" {
						shows++
						if shows == 1 {
							return tc.before, nil
						}
						return tc.after, nil
					}
					cmd := strings.Join(args, " ")
					commands = append(commands, cmd)
					if cmd == tc.fail {
						return "", errors.New("failed")
					}
					return "", nil
				},
				manual: func() (bool, error) { return manual, nil },
				resetManual: func() error {
					commands = append(commands, reset)
					if reset == tc.fail {
						return errors.New("failed")
					}
					manual = false
					return nil
				},
			}
			got, err := b.set(tc.on)
			wantErr := tc.fail != "" || (!tc.on && tc.after != masked)
			if got != tc.want || (err != nil) != wantErr || shows != 2 || !reflect.DeepEqual(commands, tc.commands) {
				t.Fatalf("set = %v, %v, %d reads, %v; want %v, error=%v, two reads, %v", got, err, shows, commands, tc.want, wantErr, tc.commands)
			}
		})
	}
}
