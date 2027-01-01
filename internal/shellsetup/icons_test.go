package shellsetup

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestShellIconsRequireLineButCanClearSavedLink(t *testing.T) {
	s := setup(t)
	const icon = 1
	target := s.snippet(Bash, IconOptions[icon].ID)
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTool(Bash, IconOptions[icon].Tool, true); err != nil {
		t.Fatal(err)
	}
	if status := s.InspectIcons(Bash)[icon]; !status.Available || status.On {
		t.Fatalf("snippet support must not depend on a startup-file edit: %+v", status)
	}
	if err := s.SetIcons(Bash, icon, true); err == nil || !strings.Contains(err.Error(), "setup line") {
		t.Fatalf("enable without line: %v", err)
	}
	if status := s.InspectIcons(Bash)[icon]; status.On {
		t.Fatal("enable without the line saved a link")
	}
	if err := s.setSnippet(Bash, IconOptions[icon].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.snippet(Bash, "load")); err != nil {
		t.Fatal(err)
	}
	if status := s.InspectIcons(Bash)[icon]; status.Available || !status.On {
		t.Fatalf("removed loader must leave the saved icon clearable: %+v", status)
	}
	if err := s.SetIcons(Bash, icon, false); err != nil {
		t.Fatal(err)
	}
	if status := s.InspectIcons(Bash)[icon]; status.On || s.Inspect(Bash).HasLine {
		t.Fatalf("clearing a saved icon changed more than its link: %+v", status)
	}
}

func TestShellIconsRefuseLodgeButCanClearSavedLinks(t *testing.T) {
	for _, withLine := range []bool{false, true} {
		name := "without loader line"
		if withLine {
			name = "with loader line"
		}
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			st := s.Inspect(Bash)
			body := "# My settings\n"
			if withLine {
				body += st.Line + "\n"
			}
			put(t, st.Path, body)
			for i, icon := range IconOptions {
				put(t, s.snippet(Bash, icon.ID), "")
				if err := s.SetTool(Bash, icon.Tool, true); err != nil {
					t.Fatal(err)
				}
				if s.InspectIcons(Bash)[i].On {
					t.Fatalf("%s started enabled", icon.ID)
				}
			}
			addLodgeSetup(t, s)
			for i, icon := range IconOptions {
				if err := s.SetIcons(Bash, i, true); !errors.Is(err, ErrLodge) {
					t.Fatalf("enabling %s with Lodge: %v", icon.ID, err)
				}
				if s.InspectIcons(Bash)[i].On {
					t.Fatalf("blocked switch saved %s", icon.ID)
				}
				if err := s.setSnippet(Bash, icon.ID, true); err != nil {
					t.Fatal(err)
				}
				if err := s.SetIcons(Bash, i, false); err != nil {
					t.Fatalf("clearing %s with Lodge: %v", icon.ID, err)
				}
				if s.InspectIcons(Bash)[i].On || !s.Inspect(Bash).Tools[icon.Tool].On {
					t.Fatalf("clearing %s did not remove only the icon link", icon.ID)
				}
			}
			if got := get(t, st.Path); got != body {
				t.Fatalf("Bash startup file changed: %q", got)
			}
		})
	}
}
