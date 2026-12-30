package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
)

const (
	softwareGuideURL  = "https://frostyard.org/docs/get-software/"
	softwareGuideText = "How this works"
)

// softwareGuide follows the Help resource switch. The guide is specific to
// Frostyard's images, not to every system that can run ChairLift.
func softwareGuide(env *Env, system *System) string {
	if !env.Enabled(navigation.HelpConfigPage, navigation.HelpGroup) {
		return ""
	}
	entries, ok := system.OSRelease()
	if ok {
		switch osReleaseValue(entries, "Image Id") {
		case "snow", "snowfield", "sundog", "floe":
			return softwareGuideURL
		}
	}
	return ""
}

func softwareGuideLink(env *Env, url string) ui.Element {
	return env.ExternalLink(softwareGuideText, url).Style(s.Underline(true))
}

// softwareIntro recommends only sources confirmed usable here. The counts can
// show pending probes; the recommendation waits for positive answers.
func (p *appsPage) softwareIntro(fp AppsStatus) {
	st := p.s
	type source struct {
		name, purpose string
		open          func()
	}
	var sources []source
	if fp.Available && st.Flatpak.toolVerified() {
		sources = append(sources, source{name: "Flatpak", purpose: "apps with a window"})
	}
	b := st.Brew
	if b.have == brewInstalled && (b.enabled(brewAppsPage, groupBrew) || b.SearchAvailable() || b.BundlesAvailable()) {
		sources = append(sources, source{name: "Homebrew", purpose: "command-line tools"})
	}
	if f := st.Features; f.available() && len(f.features) > 0 {
		sources = append(sources, source{"Features", "system software", func() { st.Env.Navigate(navigation.Features) }})
	}
	guide := softwareGuide(st.Env, st.System)
	if len(sources) == 0 && guide == "" {
		return
	}
	ui.RichText(func() {
		if len(sources) > 0 {
			ui.Text("Use ")
			for i, from := range sources {
				switch {
				case i == 1 && len(sources) == 2:
					ui.Text(" and ")
				case i > 0 && i == len(sources)-1:
					ui.Text(", and ")
				case i > 0:
					ui.Text(", ")
				}
				if from.open != nil {
					ui.Link(from.name, "").OnClick(from.open).Style(s.Underline(true))
				} else {
					ui.Text(from.name)
				}
				ui.Text(" for " + from.purpose)
			}
			ui.Text(".")
		}
		if guide != "" {
			if len(sources) > 0 {
				ui.Text(" ")
			}
			softwareGuideLink(st.Env, guide)
		}
	}).Style(s.FontSize(textSize(12.5)), s.TextColor(s.Palette.TextMuted), s.Wrap(true))
}
