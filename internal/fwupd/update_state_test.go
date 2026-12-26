package fwupd

import (
	"fmt"
	"testing"
)

// Minimal JSON for `fwupdmgr get-devices --json`, derived from the fwupd
// 2.0.17 emitter and the string-emitting revision 0c994f5f0ad1 (not a
// hardware capture). The 2.0.17 FwupdUpdateState enum defines the numbers:
// https://github.com/fwupd/fwupd/blob/2.0.17/libfwupd/fwupd-enums.h#L1224-L1272
// Outcome expectations come from docs/design/package-managers.md,
// "Verification after an install".
func TestFwupdUpdateStateWireFormats(t *testing.T) {
	before := Update{DeviceID: deviceID, CurrentVersion: "1.0", NewVersion: "2.0"}
	for _, tc := range []struct {
		name    string
		number  int
		version string
		want    InstallResult
	}{
		{"pending", 1, "1.0", InstallStaged},
		{"success", 2, "2.0", InstallFlashed},
		{"failed", 3, "2.0", InstallNotApplied}, // Failure wins over a matching version.
		{"needs-reboot", 4, "1.0", InstallStaged},
		{"failed-transient", 5, "2.0", InstallNotApplied},
	} {
		for _, wire := range []struct{ name, state, otherState string }{
			{"number", fmt.Sprint(tc.number), "1"},
			{"string", fmt.Sprintf("%q", tc.name), `"pending"`},
		} {
			t.Run(tc.name+"/"+wire.name, func(t *testing.T) {
				// An unrelated pending device must not supply the target's state.
				data := fmt.Appendf(nil, `{"Devices":[
					{"DeviceId":"9999999999999999999999999999999999999999","Version":"9.0","UpdateState":%s},
					{"DeviceId":%q,"Version":%q,"UpdateState":%s}
				]}`, wire.otherState, deviceID, tc.version, wire.state)
				state, found, err := ParseDeviceState(data, before.DeviceID)
				if err != nil || !found {
					t.Fatalf("ParseDeviceState: found=%v, err=%v", found, err)
				}
				if state.UpdateState != tc.name {
					t.Errorf("UpdateState = %q, want %q", state.UpdateState, tc.name)
				}
				if got, reason := VerifyInstall(before, state, found, err); got != tc.want {
					t.Errorf("VerifyInstall = %v (%q), want %v", got, reason, tc.want)
				}
			})
		}
	}
}

// `fwupdmgr get-updates --json` in fwupd 2.0.17 uses the same device emitter.
// A device's last update state must not hide its current update offer.
func TestParseUpdatesWithNumericUpdateState(t *testing.T) {
	data := []byte(`{"Devices":[{
		"DeviceId":"` + deviceID + `", "Version":"1.0", "Flags":["updatable"],
		"UpdateState":2, "Releases":[{"Version":"2.0"}]
	}]}`)
	updates, err := ParseUpdates(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 || updates[0].DeviceID != deviceID || updates[0].NewVersion != "2.0" || !updates[0].Installable {
		t.Errorf("ParseUpdates = %+v, want an installable 2.0 offer for %s", updates, deviceID)
	}
}
