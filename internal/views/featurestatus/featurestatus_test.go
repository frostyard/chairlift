package featurestatus

import (
	"regexp"
	"strings"
	"testing"

	"github.com/frostyard/chairlift/internal/updex"
)

// featureName is the single feature name used by every case, so the
// distinctness assertion below cannot be satisfied merely by the name
// differing between cases.
const featureName = "f"

// branch identifies which of the seven subtitle branches a case exercises. The
// distinctness assertion compares one representative case per branch.
type branch string

const (
	branchNone         branch = ""
	branchOneVersioned branch = "one update, known current version"
	branchOneUnknown   branch = "one update, empty current version"
	branchMany         branch = "several updates"
	branchCommon       branch = "no updates, agreed version"
	branchMixed        branch = "no updates, no agreed version"
	branchWaiting      branch = "at least one component needs a newer OS image"
	branchPending      branch = "no update, no wait, a component pends a reboot"
)

// needsImageNew and needsImageOld are updex's own NeedsImage phrases: the
// component's staged image requires an IMAGE_VERSION at or above that value.
const (
	needsImageNew = "needs image >= 20270101000000"
	needsImageOld = "needs image >= 20261201000000"
)

type caseSpec struct {
	name    string
	results []updex.CheckResult
	want    string
	wantOK  bool
	branch  branch
	// wantWaiting is the expected Status.WaitingForImage. Only the waiting
	// cases set it; every other case leaves it false, so the table asserts that
	// no ordinary outcome is ever reported as waiting.
	wantWaiting bool
	// wantPending is the expected Status.PendingReboot. Only the pending-reboot
	// cases set it, so the table asserts that no other outcome is ever reported
	// as pending a reboot.
	wantPending bool
}

func res(component, current, newest string, update bool) updex.CheckResult {
	return updex.CheckResult{
		Component:       component,
		CurrentVersion:  current,
		NewestVersion:   newest,
		UpdateAvailable: update,
	}
}

// resWaiting builds a check result whose component needs a newer OS image. The
// update flag is independent of NeedsImage on purpose: updex can report both at
// once, and the feature still waits.
func resWaiting(component, current, newest string, update bool, needsImage string) updex.CheckResult {
	result := res(component, current, newest, update)
	result.NeedsImage = needsImage
	return result
}

// resPending builds a check result whose new version is linked and becomes
// active at the next boot. The update flag is independent of PendingReboot on
// purpose: updex can report both at once, and the update still wins.
func resPending(component, current, newest string, update bool) updex.CheckResult {
	result := res(component, current, newest, update)
	result.RunningVersion = "1.0.0"
	result.LinkedVersion = "2.0.0"
	result.PendingReboot = true
	return result
}

// tableCases is one entry per distinguishable input shape the Features page's
// update check can hand to Feature. The waiting cases come last so the older
// cases keep their positions.
func tableCases() []caseSpec {
	cases := []caseSpec{
		{
			name:    "zero components",
			results: nil,
			wantOK:  false,
			branch:  branchNone,
		},
		{
			name:    "zero components, empty slice",
			results: []updex.CheckResult{},
			wantOK:  false,
			branch:  branchNone,
		},
		{
			name: "update in the first component only",
			results: []updex.CheckResult{
				res("comp", "1.0", "2.0", true),
				res("other", "1.0", "1.0", false),
				res("third", "1.0", "1.0", false),
			},
			want:   "f — update available for comp (v1.0 → v2.0)",
			wantOK: true,
			branch: branchOneVersioned,
		},
		{
			name: "update in a later component only",
			results: []updex.CheckResult{
				res("other", "1.0", "1.0", false),
				res("third", "1.0", "1.0", false),
				res("comp", "1.0", "2.0", true),
			},
			want:   "f — update available for comp (v1.0 → v2.0)",
			wantOK: true,
			branch: branchOneVersioned,
		},
		{
			name: "update in a middle component only",
			results: []updex.CheckResult{
				res("other", "1.0", "1.0", false),
				res("comp", "1.0", "2.0", true),
				res("third", "1.0", "1.0", false),
			},
			want:   "f — update available for comp (v1.0 → v2.0)",
			wantOK: true,
			branch: branchOneVersioned,
		},
		{
			name: "updates in several components",
			results: []updex.CheckResult{
				res("comp", "1.0", "2.0", true),
				res("other", "1.0", "1.0", false),
				res("third", "3.0", "4.0", true),
			},
			want:   "f — updates available for 2 components",
			wantOK: true,
			branch: branchMany,
		},
		{
			name: "updates in every component",
			results: []updex.CheckResult{
				res("comp", "1.0", "2.0", true),
				res("other", "1.0", "2.0", true),
				res("third", "3.0", "4.0", true),
			},
			want:   "f — updates available for 3 components",
			wantOK: true,
			branch: branchMany,
		},
		{
			name: "no updates at all",
			results: []updex.CheckResult{
				res("comp", "1.0", "1.0", false),
				res("other", "1.0", "1.0", false),
			},
			want:   "f — v1.0",
			wantOK: true,
			branch: branchCommon,
		},
		{
			name: "a component whose CurrentVersion is empty",
			results: []updex.CheckResult{
				res("comp", "", "2.0", true),
			},
			want:   "f — update available for comp (→ v2.0)",
			wantOK: true,
			branch: branchOneUnknown,
		},
		{
			name: "no updates and a component whose CurrentVersion is empty",
			results: []updex.CheckResult{
				res("comp", "", "1.0", false),
				res("other", "1.0", "1.0", false),
			},
			want:   "f — up to date",
			wantOK: true,
			branch: branchMixed,
		},
		{
			name: "components reporting different CurrentVersion values with no update",
			results: []updex.CheckResult{
				res("comp", "1.0", "1.0", false),
				res("other", "2.5", "2.5", false),
			},
			want:   "f — up to date",
			wantOK: true,
			branch: branchMixed,
		},
	}

	return append(append(cases, waitingCases()...), pendingCases()...)
}

// waitingCases is one entry per shape of the waiting branch: a waiting
// component with and without an update flag of its own, a waiting component
// beside a normally updatable one, the only waiting component last or in the
// middle after an updatable one (detection must not look at index 0 only), and
// two waiting components in input order.
func waitingCases() []caseSpec {
	return []caseSpec{
		{
			name: "one component waits with an update available too",
			results: []updex.CheckResult{
				resWaiting("comp", "1.0", "2.0", true, needsImageNew),
			},
			want:        "f — waiting for a newer OS image (comp: needs image >= 20270101000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
		{
			name: "one component waits with no update available",
			results: []updex.CheckResult{
				resWaiting("comp", "1.0", "1.0", false, needsImageNew),
			},
			want:        "f — waiting for a newer OS image (comp: needs image >= 20270101000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
		{
			name: "one component waits while another has an update",
			results: []updex.CheckResult{
				resWaiting("comp", "1.0", "2.0", true, needsImageNew),
				res("other", "1.0", "2.0", true),
				res("third", "1.0", "1.0", false),
			},
			want:        "f — waiting for a newer OS image (comp: needs image >= 20270101000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
		{
			name: "the only waiting component is last, after an update",
			results: []updex.CheckResult{
				res("other", "1.0", "2.0", true),
				res("third", "1.0", "1.0", false),
				resWaiting("comp", "1.0", "1.0", false, needsImageNew),
			},
			want:        "f — waiting for a newer OS image (comp: needs image >= 20270101000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
		{
			name: "the only waiting component is in the middle, after an update",
			results: []updex.CheckResult{
				res("other", "1.0", "2.0", true),
				resWaiting("comp", "1.0", "2.0", true, needsImageNew),
				res("third", "1.0", "1.0", false),
			},
			want:        "f — waiting for a newer OS image (comp: needs image >= 20270101000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
		{
			name: "two components wait, listed in input order",
			results: []updex.CheckResult{
				resWaiting("comp", "1.0", "2.0", true, needsImageNew),
				res("other", "1.0", "1.0", false),
				resWaiting("third", "3.0", "4.0", true, needsImageOld),
			},
			want: "f — waiting for a newer OS image (comp: needs image >= 20270101000000, " +
				"third: needs image >= 20261201000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
	}
}

// pendingCases is one entry per shape of the pending-reboot branch: one
// pending component, several, a pending component beside an update (the update
// wins), a pending component beside a waiting one (the wait wins), and the only
// pending component in the middle or last after ordinary components (detection
// must not look at index 0 only).
func pendingCases() []caseSpec {
	return []caseSpec{
		{
			name: "one component pends a reboot",
			results: []updex.CheckResult{
				resPending("comp", "1.0", "2.0", false),
			},
			want:        "f — changes apply after reboot",
			wantOK:      true,
			branch:      branchPending,
			wantPending: true,
		},
		{
			name: "several components pend a reboot",
			results: []updex.CheckResult{
				resPending("comp", "1.0", "2.0", false),
				res("other", "1.0", "1.0", false),
				resPending("third", "3.0", "4.0", false),
			},
			want:        "f — changes apply after reboot",
			wantOK:      true,
			branch:      branchPending,
			wantPending: true,
		},
		{
			name: "a pending component beside an update still reads as the update",
			results: []updex.CheckResult{
				resPending("comp", "1.0", "2.0", true),
				res("other", "1.0", "1.0", false),
			},
			want:   "f — update available for comp (v1.0 → v2.0)",
			wantOK: true,
			branch: branchOneVersioned,
		},
		{
			name: "a pending component beside a waiting one reads as the wait",
			results: []updex.CheckResult{
				resPending("comp", "1.0", "2.0", false),
				resWaiting("other", "1.0", "1.0", false, needsImageNew),
			},
			want:        "f — waiting for a newer OS image (other: needs image >= 20270101000000)",
			wantOK:      true,
			branch:      branchWaiting,
			wantWaiting: true,
		},
		{
			name: "the only pending component is in the middle",
			results: []updex.CheckResult{
				res("other", "1.0", "1.0", false),
				resPending("comp", "1.0", "2.0", false),
				res("third", "1.0", "1.0", false),
			},
			want:        "f — changes apply after reboot",
			wantOK:      true,
			branch:      branchPending,
			wantPending: true,
		},
		{
			name: "the only pending component is last",
			results: []updex.CheckResult{
				res("other", "1.0", "1.0", false),
				res("third", "2.0", "2.0", false),
				resPending("comp", "1.0", "2.0", false),
			},
			want:        "f — changes apply after reboot",
			wantOK:      true,
			branch:      branchPending,
			wantPending: true,
		},
	}
}

func TestFeatureTable(t *testing.T) {
	for _, tc := range tableCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Feature(featureName, tc.results)

			if ok != tc.wantOK {
				t.Fatalf("Feature(%q, %#v) ok = %t, want %t", featureName, tc.results, ok, tc.wantOK)
			}
			if !ok {
				return
			}

			if got.Subtitle != tc.want {
				t.Errorf("Feature(%q, %#v).Subtitle = %q, want %q",
					featureName, tc.results, got.Subtitle, tc.want)
			}

			if got.WaitingForImage != tc.wantWaiting {
				t.Errorf("Feature(%q, %#v).WaitingForImage = %t, want %t",
					featureName, tc.results, got.WaitingForImage, tc.wantWaiting)
			}

			if got.PendingReboot != tc.wantPending {
				t.Errorf("Feature(%q, %#v).PendingReboot = %t, want %t",
					featureName, tc.results, got.PendingReboot, tc.wantPending)
			}

			// HasUpdate is an OR across EVERY element, not a look at index 0,
			// minus the waiting branch: one component that needs a newer OS image
			// keeps the whole feature unlinked, so it has no update.
			wantUpdate := false
			for _, r := range tc.results {
				if r.NeedsImage != "" {
					wantUpdate = false
					break
				}
				if r.UpdateAvailable {
					wantUpdate = true
				}
			}
			if got.HasUpdate != wantUpdate {
				t.Errorf("Feature(%q, %#v).HasUpdate = %t, want %t",
					featureName, tc.results, got.HasUpdate, wantUpdate)
			}
		})
	}
}

func TestFeatureHasUpdateWhenAnyComponentReportsOne(t *testing.T) {
	for _, tc := range tableCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Feature(featureName, tc.results)
			if !ok {
				return
			}

			// The update rule is the OR over every element of the slice, and the
			// waiting branch overrides it: a component that needs a newer OS image
			// keeps the whole feature unlinked, so the feature has no update.
			any, waits := false, false
			for _, r := range tc.results {
				if r.UpdateAvailable {
					any = true
				}
				if r.NeedsImage != "" {
					waits = true
				}
			}
			want := any && !waits
			if got.HasUpdate != want {
				t.Errorf("HasUpdate = %t, want %t (any component updates: %t, any waits for an image: %t)",
					got.HasUpdate, want, any, waits)
			}
		})
	}
}

// TestFeatureWaitingForImageTable asserts the whole waiting Status: the
// subtitle, HasUpdate false, and WaitingForImage true. A waiting feature is not
// an update even when a component's own UpdateAvailable is true.
func TestFeatureWaitingForImageTable(t *testing.T) {
	for _, tc := range waitingCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Feature(featureName, tc.results)
			if !ok {
				t.Fatalf("Feature(%q, %#v) ok = false, want true", featureName, tc.results)
			}
			if got.Subtitle != tc.want {
				t.Errorf("Feature(%q, %#v).Subtitle = %q, want %q",
					featureName, tc.results, got.Subtitle, tc.want)
			}
			if got.HasUpdate {
				t.Errorf("Feature(%q, %#v).HasUpdate = true, want false: a waiting feature is not an update",
					featureName, tc.results)
			}
			if !got.WaitingForImage {
				t.Errorf("Feature(%q, %#v).WaitingForImage = false, want true",
					featureName, tc.results)
			}
			if !strings.Contains(got.Subtitle, "waiting for a newer OS image") {
				t.Errorf("subtitle %q must say the feature waits for a newer OS image", got.Subtitle)
			}
		})
	}
}

// TestFeaturePendingRebootIsNeitherAnUpdateNorAWait asserts the whole pending
// Status, and that its words are the update toast's own words.
func TestFeaturePendingRebootIsNeitherAnUpdateNorAWait(t *testing.T) {
	results := []updex.CheckResult{
		res("other", "1.0", "1.0", false),
		resPending("comp", "1.0", "2.0", false),
	}

	got, ok := Feature(featureName, results)
	if !ok {
		t.Fatalf("Feature(%q, %#v) ok = false, want true", featureName, results)
	}
	if !got.PendingReboot {
		t.Errorf("Feature(%q, %#v).PendingReboot = false, want true", featureName, results)
	}
	if got.HasUpdate {
		t.Errorf("Feature(%q, %#v).HasUpdate = true, want false: a pending reboot is not an update",
			featureName, results)
	}
	if got.WaitingForImage {
		t.Errorf("Feature(%q, %#v).WaitingForImage = true, want false: a pending reboot is not a wait",
			featureName, results)
	}
	const want = "f — changes apply after reboot"
	if got.Subtitle != want {
		t.Errorf("Feature(%q, %#v).Subtitle = %q, want %q", featureName, results, got.Subtitle, want)
	}
}

func TestFeatureWithZeroComponentsIsSkipped(t *testing.T) {
	for _, results := range [][]updex.CheckResult{nil, {}} {
		// The caller contract is "leave the row alone"; the Status is not
		// relied upon, so only ok is asserted.
		if _, ok := Feature(featureName, results); ok {
			t.Errorf("Feature(%q, %#v) ok = true, want false so the caller leaves the existing subtitle untouched",
				featureName, results)
		}
	}
}

func TestFeatureNeverRendersABareV(t *testing.T) {
	bareV := regexp.MustCompile(`v(\s|$|—|→)`)

	for _, tc := range tableCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Feature(featureName, tc.results)
			if !ok {
				return
			}
			if loc := bareV.FindString(got.Subtitle); loc != "" {
				t.Errorf("Feature(%q, %#v).Subtitle = %q renders a bare %q",
					featureName, tc.results, got.Subtitle, loc)
			}
		})
	}
}

func TestFeatureEmptyCurrentVersionOmitsTheVersionArrowSource(t *testing.T) {
	results := []updex.CheckResult{res("comp", "", "2.0", true)}

	got, ok := Feature(featureName, results)
	if !ok {
		t.Fatalf("Feature(%q, %#v) ok = false, want true", featureName, results)
	}

	const want = "f — update available for comp (→ v2.0)"
	if got.Subtitle != want {
		t.Errorf("Feature(%q, %#v).Subtitle = %q, want %q", featureName, results, got.Subtitle, want)
	}
	if strings.Contains(got.Subtitle, "v ") {
		t.Errorf("subtitle %q contains a bare %q", got.Subtitle, "v ")
	}
	if strings.HasSuffix(got.Subtitle, "v") {
		t.Errorf("subtitle %q ends in a bare %q", got.Subtitle, "v")
	}
}

func TestSubtitleBranchesArePairwiseDistinct(t *testing.T) {
	seen := make(map[branch]string)
	for _, tc := range tableCases() {
		if tc.branch == branchNone {
			continue
		}
		if _, ok := seen[tc.branch]; ok {
			continue
		}
		got, ok := Feature(featureName, tc.results)
		if !ok {
			t.Fatalf("case %q: Feature ok = false, want true", tc.name)
		}
		seen[tc.branch] = got.Subtitle
	}

	if len(seen) != 7 {
		t.Fatalf("covered %d subtitle branches, want all 7", len(seen))
	}

	for a, subA := range seen {
		for b, subB := range seen {
			if a != b && subA == subB {
				t.Errorf("branch %q and branch %q both produce %q; every branch must be distinguishable",
					a, b, subA)
			}
		}
	}
}

func TestSubtitleSingularOneUpdate(t *testing.T) {
	results := []updex.CheckResult{
		res("comp", "1.0", "2.0", true),
		res("other", "1.0", "1.0", false),
	}

	got, _ := Feature(featureName, results)
	const want = "f — update available for comp (v1.0 → v2.0)"
	if got.Subtitle != want {
		t.Errorf("Subtitle = %q, want %q", got.Subtitle, want)
	}
	if strings.Contains(got.Subtitle, "updates available") {
		t.Errorf("Subtitle = %q, want the singular %q", got.Subtitle, "update available")
	}
}

func TestSubtitlePluralMultipleUpdates(t *testing.T) {
	results := []updex.CheckResult{
		res("comp", "1.0", "2.0", true),
		res("other", "1.0", "2.0", true),
	}

	got, _ := Feature(featureName, results)
	const want = "f — updates available for 2 components"
	if got.Subtitle != want {
		t.Errorf("Subtitle = %q, want %q", got.Subtitle, want)
	}
	if !strings.Contains(got.Subtitle, "updates available") {
		t.Errorf("Subtitle = %q, want the plural %q", got.Subtitle, "updates available")
	}
}

// counts returns how many rows offer an update and how many wait.
func counts(s Summary) (updates, waiting int) {
	for _, status := range s.Rows {
		if status.HasUpdate {
			updates++
		}
		if status.WaitingForImage {
			waiting++
		}
	}
	return updates, waiting
}

// TestAnswered: a transfer without a result that is not inactive either did
// not answer. updex leaves such a transfer out without an error when its
// source offers no version.
func TestAnswered(t *testing.T) {
	inactive := []updex.InactiveTransfer{{Component: "b"}}
	failed := res("a", "1.0", "", false)
	failed.Error = "offline"
	for _, tc := range []struct {
		name      string
		transfers []string
		results   []updex.CheckResult
		inactive  []updex.InactiveTransfer
		want      bool
	}{
		{"every transfer has a result", []string{"a"}, []updex.CheckResult{res("a", "1.0", "1.0", false)}, nil, true},
		{"the rest is inactive", []string{"a", "b"}, []updex.CheckResult{res("a", "1.0", "1.0", false)}, inactive, true},
		{"no transfers", nil, nil, nil, true},
		{"one is missing", []string{"a", "b"}, []updex.CheckResult{res("a", "1.0", "1.0", false)}, nil, false},
		{"one failed", []string{"a"}, []updex.CheckResult{failed}, nil, false},
		{"no result at all", []string{"a"}, nil, nil, false},
	} {
		if got := Answered(tc.transfers, tc.results, tc.inactive); got != tc.want {
			t.Errorf("%s: Answered = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// check builds one check entry: a feature name and its components' results.
func check(name string, results ...updex.CheckResult) updex.FeatureCheck {
	return updex.FeatureCheck{Feature: name, Results: results}
}

// summarizeCases is one entry per shape Summarize must decide: which names it
// answers for, which check entries it ignores, and how it counts. The entries
// that must be counted are placed first, in the middle and last, and one case
// has the only countable entries after an unknown and an empty one, so a
// first-element-only implementation fails.
func summarizeCases() []struct {
	name        string
	names       []string
	checks      []updex.FeatureCheck
	wantUpdates int
	wantWaiting int
	// wantRows maps every expected row name to whether that row must report a
	// pending reboot. len(wantRows) is the expected number of rows.
	wantRows map[string]bool
} {
	return []struct {
		name        string
		names       []string
		checks      []updex.FeatureCheck
		wantUpdates int
		wantWaiting int
		wantRows    map[string]bool
	}{
		{
			name:  "a check entry for a name the page has no row for is ignored",
			names: []string{"a"},
			checks: []updex.FeatureCheck{
				check("a", res("comp", "1.0", "2.0", true)),
				check("b", res("comp", "1.0", "2.0", true)),
			},
			wantUpdates: 1,
			wantRows:    map[string]bool{"a": false},
		},
		{
			name:  "a feature whose check reported no components is not a row",
			names: []string{"a", "b"},
			checks: []updex.FeatureCheck{
				check("a", res("comp", "1.0", "2.0", true)),
				check("b"),
			},
			wantUpdates: 1,
			wantRows:    map[string]bool{"a": false},
		},
		{
			name:  "a feature with no check entry at all is not a row",
			names: []string{"a", "b", "c"},
			checks: []updex.FeatureCheck{
				check("a", res("comp", "1.0", "1.0", false)),
			},
			wantRows: map[string]bool{"a": false},
		},
		{
			name:  "updates, waits and pending reboots are counted apart",
			names: []string{"a", "b", "c"},
			checks: []updex.FeatureCheck{
				check("a", res("comp", "1.0", "2.0", true)),
				check("b", resWaiting("comp", "1.0", "2.0", true, needsImageNew)),
				check("c", resPending("comp", "1.0", "2.0", false)),
			},
			wantUpdates: 1,
			wantWaiting: 1,
			wantRows:    map[string]bool{"a": false, "b": false, "c": true},
		},
		{
			name:  "a duplicate entry for one feature is counted once, last entry wins",
			names: []string{"a"},
			checks: []updex.FeatureCheck{
				check("a", res("comp", "1.0", "2.0", true)),
				check("a", res("comp", "2.0", "2.0", false)),
			},
			wantRows: map[string]bool{"a": false},
		},
		{
			name:  "a duplicate entry for one waiting feature is counted once",
			names: []string{"a"},
			checks: []updex.FeatureCheck{
				check("a", resWaiting("comp", "1.0", "2.0", true, needsImageNew)),
				check("a", resWaiting("comp", "1.0", "2.0", true, needsImageNew)),
			},
			wantWaiting: 1,
			wantRows:    map[string]bool{"a": false},
		},
		{
			name:  "the countable entries are not the first ones",
			names: []string{"a", "b", "c", "d"},
			checks: []updex.FeatureCheck{
				check("zzz", res("comp", "1.0", "2.0", true)),
				check("a"),
				check("b", res("comp", "1.0", "1.0", false)),
				check("c", res("comp", "1.0", "2.0", true)),
				check("d", resWaiting("comp", "1.0", "2.0", true, needsImageNew)),
			},
			wantUpdates: 1,
			wantWaiting: 1,
			wantRows:    map[string]bool{"b": false, "c": false, "d": false},
		},
		{
			name:     "no check entries at all",
			names:    []string{"a"},
			checks:   nil,
			wantRows: map[string]bool{},
		},
	}
}

func TestSummarize(t *testing.T) {
	for _, tc := range summarizeCases() {
		t.Run(tc.name, func(t *testing.T) {
			got := Summarize(tc.names, tc.checks)

			if len(got.Rows) != len(tc.wantRows) {
				t.Fatalf("Summarize rows = %v, want %d rows (%v)", got.Rows, len(tc.wantRows), tc.wantRows)
			}
			for name, wantPending := range tc.wantRows {
				status, ok := got.Rows[name]
				if !ok {
					t.Errorf("Summarize rows have no %q, want a row for every feature the check answered for", name)
					continue
				}
				if status.PendingReboot != wantPending {
					t.Errorf("row %q PendingReboot = %t, want %t", name, status.PendingReboot, wantPending)
				}
				if status.Subtitle == "" {
					t.Errorf("row %q has an empty subtitle", name)
				}
			}
			for _, name := range tc.names {
				if _, want := tc.wantRows[name]; want {
					continue
				}
				if _, ok := got.Rows[name]; ok {
					t.Errorf("rows contain %q, want no row for a feature the check did not answer for", name)
				}
			}

			if updates, waiting := counts(got); updates != tc.wantUpdates || waiting != tc.wantWaiting {
				t.Errorf("rows give %d updates and %d waiting, want %d and %d", updates, waiting, tc.wantUpdates, tc.wantWaiting)
			}
		})
	}
}

// TestSummarizePendingRebootIsCountedInNeitherCount: a pending reboot is a real state, but it is not an update and
// not a wait, so it changes no number.
func TestSummarizePendingRebootIsCountedInNeitherCount(t *testing.T) {
	got := Summarize(
		[]string{"a"},
		[]updex.FeatureCheck{check("a", resPending("comp", "1.0", "2.0", false))},
	)

	if !got.Rows["a"].PendingReboot {
		t.Fatalf("Summarize row a PendingReboot = false, want true")
	}
	if updates, waiting := counts(got); updates != 0 || waiting != 0 {
		t.Errorf("a pending reboot counts as %d updates and %d waiting, want none", updates, waiting)
	}
}

func TestFeatureRollbackHolds(t *testing.T) {
	cur := func(c string, mod func(*updex.CheckResult)) updex.CheckResult {
		r := updex.CheckResult{Component: c, CurrentVersion: "2.0", NewestVersion: "2.0"}
		if mod != nil {
			mod(&r)
		}
		return r
	}
	rejected := func(r *updex.CheckResult) { r.RollbackRejected = "2.1" }
	heldBy := func(r *updex.CheckResult) {
		r.RollbackHeldBy = "grp: it advances only when grp updates (or run 'updex features rollback --clear grp')"
	}
	for _, tc := range []struct {
		name    string
		results []updex.CheckResult
		held    bool
		want    string
		update  bool
		pending bool
		waiting bool
	}{
		{"rejected", []updex.CheckResult{cur("a", rejected)}, true, "a — held at v2.0 by a feature rollback — rejected v2.1", false, false, false},
		{"held by", []updex.CheckResult{cur("a", heldBy)}, true, "a — held at v2.0 by a feature rollback — held with a related component or feature", false, false, false},
		{"both fields on one component", []updex.CheckResult{cur("a", func(r *updex.CheckResult) { rejected(r); heldBy(r) })}, true, "a — held at v2.0 by a feature rollback — held with a related component or feature", false, false, false},
		{"multi", []updex.CheckResult{cur("x", rejected), cur("y", heldBy), cur("z", nil)}, true, "a — held at v2.0 by a feature rollback — x rejected v2.1, y held with a related component or feature", false, false, false},
		{"disagreeing versions", []updex.CheckResult{cur("x", rejected), {Component: "y", CurrentVersion: "1.0"}}, true, "a — held by a feature rollback — x rejected v2.1", false, false, false},
		{"stale rejection is ordinary current", []updex.CheckResult{{Component: "a", CurrentVersion: "3.0.0", NewestVersion: "3.0.0", RollbackRejected: "2.0.0"}}, false, "a — v3.0.0", false, false, false},
		{"rejection equal to newest holds", []updex.CheckResult{{Component: "a", CurrentVersion: "1.0.0", NewestVersion: "2.0.0", RollbackRejected: "2.0.0"}}, true, "a — held at v1.0.0 by a feature rollback — rejected v2.0.0", false, false, false},
		{"ordinary current", []updex.CheckResult{cur("a", nil), cur("b", nil)}, false, "a — v2.0", false, false, false},
		{"update elsewhere wins", []updex.CheckResult{cur("x", rejected), {Component: "y", CurrentVersion: "1", NewestVersion: "2", UpdateAvailable: true}}, false, "a — update available for y (v1 → v2)", true, false, false},
		{"pending reboot wins", []updex.CheckResult{cur("x", rejected), cur("y", func(r *updex.CheckResult) { r.PendingReboot = true })}, false, "a — changes apply after reboot", false, true, false},
		{"needs image wins", []updex.CheckResult{cur("x", heldBy), cur("y", func(r *updex.CheckResult) { r.NeedsImage = "needs image >= 9" })}, false, "a — waiting for a newer OS image (y: needs image >= 9)", false, false, true},
		{"errored component not judged", []updex.CheckResult{cur("x", func(r *updex.CheckResult) { rejected(r); r.Error = "boom" })}, false, "a — v2.0", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Feature("a", tc.results)
			if !ok || got.Subtitle != tc.want || got.Held != tc.held ||
				got.HasUpdate != tc.update || got.PendingReboot != tc.pending || got.WaitingForImage != tc.waiting {
				t.Errorf("Feature = %+v, %v; want held=%v %q", got, ok, tc.held, tc.want)
			}
			if strings.Contains(got.Subtitle, "updex") || strings.Contains(got.Subtitle, "grp") || strings.Contains(strings.ToLower(got.Subtitle), "os rolled") {
				t.Errorf("subtitle %q leaks a command or blames the OS", got.Subtitle)
			}
		})
	}
	s := Summarize([]string{"a"}, []updex.FeatureCheck{{Feature: "a", Results: []updex.CheckResult{cur("a", rejected)}}})
	if updates, waiting := counts(s); updates != 0 || waiting != 0 || !s.Rows["a"].Held {
		t.Errorf("a hold is counted as an update or wait: %+v", s)
	}
}

// A prerelease of the rejected version sorts below it in updex, so it is held.
func TestFeatureHeldPrereleaseMatchesUpdex(t *testing.T) {
	got, ok := Feature("a", []updex.CheckResult{{Component: "a", CurrentVersion: "0.9.0", NewestVersion: "1.0.0-rc1", RollbackRejected: "1.0.0"}})
	if !ok || !got.Held || got.HasUpdate || got.Subtitle != "a — held at v0.9.0 by a feature rollback — rejected v1.0.0" {
		t.Errorf("Feature = %+v, %v", got, ok)
	}
}

func TestOffButRunning(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transfers []updex.TransferStatus
		want      string
	}{
		{name: "no transfers", transfers: nil, want: ""},
		{name: "off and not merged", transfers: []updex.TransferStatus{{Component: "a"}}, want: ""},
		{name: "merged, no link", transfers: []updex.TransferStatus{{Component: "a", RunningVersion: "1.0"}}, want: "It keeps running until the restart."},
		{name: "merged, unknown version, no link", transfers: []updex.TransferStatus{{Component: "a", RunningVersion: "unknown"}}, want: "It keeps running until the restart."},
		{name: "merged and linked", transfers: []updex.TransferStatus{{Component: "a", RunningVersion: "1.0", LinkedVersion: "1.0"}}, want: "It keeps running."},
		{name: "one component still linked", transfers: []updex.TransferStatus{
			{Component: "a", RunningVersion: "1.0"},
			{Component: "b", RunningVersion: "1.0", LinkedVersion: "1.0"},
		}, want: "It keeps running."},
		{name: "state unreadable", transfers: []updex.TransferStatus{
			{Component: "a", RunningVersion: "1.0", Error: "failed to inspect sysext link: denied"},
		}, want: "It keeps running."},
		{name: "one running, another unreadable", transfers: []updex.TransferStatus{
			{Component: "a", RunningVersion: "1.0"},
			{Component: "b", Error: "failed to read merged state: denied"},
		}, want: "It keeps running."},
		{name: "error without a running version", transfers: []updex.TransferStatus{
			{Component: "a", Error: "failed to read merged state: denied"},
		}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := OffButRunning(tc.transfers); got != tc.want {
				t.Errorf("OffButRunning = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNoVersionFound(t *testing.T) {
	t.Parallel()
	inactive := []updex.InactiveTransfer{{Component: "other"}}
	for _, tc := range []struct {
		name    string
		check   updex.FeatureCheck
		status  updex.TransferStatus
		omitApp bool
		want    bool
	}{
		{name: "successful empty answer", want: true},
		{name: "sibling component inactive", check: updex.FeatureCheck{Inactive: inactive}, want: true},
		{name: "all inactive", check: updex.FeatureCheck{Inactive: []updex.InactiveTransfer{{Component: "app"}, {Component: "other"}}}},
		{name: "component failed", check: updex.FeatureCheck{HasComponentError: true}},
		{name: "offered version", check: updex.FeatureCheck{Results: []updex.CheckResult{{Component: "app", NewestVersion: "1", UpdateAvailable: true}}}},
		{name: "linked next boot", status: updex.TransferStatus{LinkedVersion: "1"}},
		{name: "merged without a recorded version", status: updex.TransferStatus{RunningVersion: "unknown"}},
		{name: "status unreadable", status: updex.TransferStatus{Error: "cannot read merge state"}},
		{name: "status absent", omitApp: true},
		{name: "staged and waiting for an image", status: updex.TransferStatus{NeedsImage: "needs image >= 9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			transfers := []string{"other", "app"}
			statuses := []updex.TransferStatus{{Component: "other"}}
			if !tc.omitApp {
				status := tc.status
				status.Component = "app"
				statuses = append(statuses, status)
			}
			if got := NoVersionFound(transfers, statuses, tc.check); got != tc.want {
				t.Errorf("NoVersionFound = %v, want %v", got, tc.want)
			}
		})
	}
}
