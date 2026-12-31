package launchmode

import "testing"

func TestParseArgsReadsLauncherActions(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		dryRun       bool
		checkUpdates bool
		features     bool
	}{
		{"plain", nil, false, false, false},
		{"dry run", []string{FlagDryRun}, true, false, false},
		{"check updates", []string{FlagCheckUpdates}, false, true, false},
		{"features", []string{FlagFeatures}, false, false, true},
		{"last action wins when check updates is last", []string{FlagFeatures, FlagCheckUpdates}, false, true, false},
		{"last action wins when features is last", []string{FlagCheckUpdates, FlagFeatures}, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := ParseArgs(tc.args)
			if o.CheckUpdates != tc.checkUpdates || o.Features != tc.features {
				t.Errorf("ParseArgs(%q) = %+v, want CheckUpdates=%t Features=%t", tc.args, o, tc.checkUpdates, tc.features)
			}
			if o.DryRun != tc.dryRun || o.FirstRun {
				t.Errorf("ParseArgs(%q) = %+v, want DryRun=%t FirstRun=false", tc.args, o, tc.dryRun)
			}
			if o.ID() != AppID {
				t.Errorf("ParseArgs(%q).ID() = %q, want %q", tc.args, o.ID(), AppID)
			}
		})
	}
}
