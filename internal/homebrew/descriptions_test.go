package homebrew

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestDescriptionsWithRunsOneTypedCallAndParsesOutput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   PackageKind
		names  []string
		output string
		flag   string
		want   map[string]string
	}{
		{
			name:  "formulae",
			kind:  Formula,
			names: []string{"homebrew/core/git", "owner/tap/tool"},
			output: "git: Distributed revision control system\n" +
				"owner/tap/tool: A tool from another tap\n",
			flag: "--formula",
			want: map[string]string{
				"homebrew/core/git": "Distributed revision control system",
				"owner/tap/tool":    "A tool from another tap",
			},
		},
		{
			name:  "casks",
			kind:  Cask,
			names: []string{"firefox", "font-inter", "nodesc"},
			output: "firefox: (Firefox) Web browser\n" +
				"font-inter: (Inter, Inter Display) Font family\n" +
				"nodesc: (No Description)\n",
			flag: "--cask",
			want: map[string]string{
				"firefox":    "Web browser",
				"font-inter": "Font family",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls [][]string
			run := func(args ...string) (string, error) {
				calls = append(calls, append([]string(nil), args...))
				return tc.output, nil
			}
			got, err := descriptionsWith(run, tc.names, tc.kind)
			if err != nil {
				t.Fatalf("descriptionsWith: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("descriptions = %#v, want %#v", got, tc.want)
			}
			wantCall := append([]string{"desc", tc.flag}, tc.names...)
			if len(calls) != 1 || !reflect.DeepEqual(calls[0], wantCall) {
				t.Errorf("calls = %v, want one %v", calls, wantCall)
			}
		})
	}
}

func TestDescriptionsWithCapsTheNamesInOneCall(t *testing.T) {
	names := make([]string, SearchDescriptionLimit+5)
	for i := range names {
		names[i] = fmt.Sprintf("package-%02d", i)
	}
	var calls [][]string
	run := func(args ...string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		return "", nil
	}
	got, err := descriptionsWith(run, names, Formula)
	if err != nil {
		t.Fatalf("descriptionsWith: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("descriptions = %#v, want none", got)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want one", len(calls))
	}
	asked := calls[0][2:]
	if len(asked) != SearchDescriptionLimit || asked[0] != names[0] || asked[len(asked)-1] != names[SearchDescriptionLimit-1] {
		t.Errorf("asked names = %v, want the first %d", asked, SearchDescriptionLimit)
	}
}

func TestDescriptionsWithKeepsPartialAnswersAndIgnoresOtherLines(t *testing.T) {
	run := func(args ...string) (string, error) {
		return "==> Description headers are not packages\n" +
			"known: A useful description\n" +
			"not-requested: Must not be published\n" +
			"missing:\n", nil
	}
	got, err := descriptionsWith(run, []string{"known", "missing"}, Formula)
	if err != nil {
		t.Fatalf("descriptionsWith: %v", err)
	}
	want := map[string]string{"known": "A useful description"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("descriptions = %#v, want %#v", got, want)
	}
}

func TestDescriptionsWithPropagatesLookupFailure(t *testing.T) {
	wantErr := errors.New("lookup timed out")
	run := func(args ...string) (string, error) { return "", wantErr }
	if _, err := descriptionsWith(run, []string{"git"}, Formula); !errors.Is(err, wantErr) {
		t.Errorf("error = %v, want %v", err, wantErr)
	}
}

func TestDescriptionsWithEmptyNamesDoesNotRunBrew(t *testing.T) {
	run := func(args ...string) (string, error) {
		t.Fatalf("unexpected brew call: %v", args)
		return "", nil
	}
	got, err := descriptionsWith(run, nil, Cask)
	if err != nil || len(got) != 0 {
		t.Errorf("descriptionsWith = %#v, %v; want an empty map and no error", got, err)
	}
}

func TestDescriptionsWithRejectsAnUnknownKind(t *testing.T) {
	run := func(args ...string) (string, error) {
		t.Fatalf("unexpected brew call: %v", args)
		return "", nil
	}
	_, err := descriptionsWith(run, []string{"git"}, PackageKind("other"))
	if err == nil || !strings.Contains(err.Error(), "unknown Homebrew package kind") {
		t.Errorf("error = %v, want an unknown-kind diagnostic", err)
	}
}
