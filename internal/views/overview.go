package views

import (
	_ "embed"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// defaultHealthApp is the system monitor the health group opens when its
// configuration names none: GNOME System Monitor, the first entry of
// defaultHealthApps.
const defaultHealthApp = "org.gnome.SystemMonitor"

// defaultHealthApps is the default order of system monitor candidates:
// GNOME System Monitor, then KDE System Monitor. It matches
// defaultConfig's health_group and the shipped configuration files.
var defaultHealthApps = []string{defaultHealthApp, "org.kde.plasma-systemmonitor"}

// overviewPage is the Overview: the system image hero with the one main
// action, figures of the other pages, the live chart, the disk, the recent
// activity and the system details. It belongs to the UI thread.
type overviewPage struct {
	s *Store
	// sources are the update sources the hero and the figures count:
	// Store.Sources, which tests replace.
	sources func() []UpdateSource
	// launch starts a desktop application by its ID; it runs on a
	// goroutine (Env.launchApp).
	launch               func(appID string) error
	healthID, healthName string
	healthResolved       bool
	healthLoading        bool

	// checkNow is the mounted button, if the current state offers it. Its
	// element ID is also the basis for its accessibility object's identity.
	checkNow ui.Element
}

// NewOverviewPage returns the Overview page.
func NewOverviewPage(s *Store) Page {
	return &overviewPage{s: s, sources: s.Sources, launch: launchDesktopApp}
}

// heroState is what the hero offers now.
type heroState int

const (
	// heroNone offers nothing: no update source is configured.
	heroNone heroState = iota
	// heroUpToDate: nothing to update.
	heroUpToDate
	// heroWorking: jobs run; the hero follows the batch.
	heroWorking
	// heroUpdate: items "Update everything" covers exist.
	heroUpdate
	// heroRestart: an image is staged and applies on restart. ChairLift
	// never restarts the computer itself.
	heroRestart
	// heroReview: only items that wait for the user remain (firmware to
	// confirm, held packages).
	heroReview
)

// updateTally counts what the update sources offer.
type updateTally struct {
	items, sources          int
	runnable, confirm, held int
	checking                bool
	// checkedAt is the oldest last check of the sources that ended one.
	checkedAt time.Time
	// applicable counts the sources; failed names those whose last check
	// failed. "Up to date" is claimed only when none failed.
	applicable int
	failed     []string
	// unchecked names the applicable sources that never ended a check and
	// are not checking now; the oldest completed check says nothing of them.
	unchecked []string
	// noSources is set by tallyUpdates when no source applies: no check can
	// have run, so nothing is "checked" or "current".
	noSources bool
}

func tallyUpdates(sources []UpdateSource) updateTally {
	var t updateTally
	for _, src := range sources {
		st := src.Status()
		if !st.Available {
			continue
		}
		t.applicable++
		switch {
		case st.Checking:
		case st.Err != "":
			t.failed = append(t.failed, src.Title())
		case st.CheckedAt.IsZero():
			t.unchecked = append(t.unchecked, src.Title())
		}
		t.checking = t.checking || st.Checking
		if !st.CheckedAt.IsZero() && (t.checkedAt.IsZero() || st.CheckedAt.Before(t.checkedAt)) {
			t.checkedAt = st.CheckedAt
		}
		items := src.Items()
		if len(items) > 0 {
			t.sources++
		}
		for _, it := range items {
			t.items++
			switch {
			case it.Held:
				t.held++
			case it.Confirm:
				t.confirm++
			default:
				t.runnable++
			}
		}
	}
	t.noSources = t.applicable == 0
	return t
}

// heroStateOf decides the hero's state. Running jobs come first, then what
// "Update everything" would do, then a staged image, then what waits for
// the user.
func heroStateOf(updates, busy, staged bool, t updateTally) heroState {
	switch {
	case busy:
		return heroWorking
	case updates && t.runnable > 0:
		return heroUpdate
	case staged:
		return heroRestart
	case !updates:
		return heroNone
	case t.confirm+t.held > 0:
		return heroReview
	}
	return heroUpToDate
}

func overviewPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// overviewChecked says when the sources were last checked.
func overviewChecked(at, now time.Time) string {
	if at.IsZero() {
		return "Not checked yet"
	}
	w := activity.When(at, now)
	switch {
	case w == "just now" || strings.HasSuffix(w, " ago"):
		return "Checked " + w
	case w == "Yesterday":
		return "Checked yesterday"
	}
	return "Checked on " + w
}

// waitingNote says what waits for the user, "" for nothing.
func waitingNote(t updateTally) string {
	switch {
	case t.confirm > 0 && t.held == 0:
		return overviewPlural(t.confirm, "firmware update waits for you", "firmware updates wait for you")
	case t.confirm+t.held > 0:
		return overviewPlural(t.confirm+t.held, "update waits for you", "updates wait for you")
	}
	return ""
}

// heroText is the hero's headline and the line under it for a state.
func heroText(state heroState, info SystemInfo, t updateTally, now time.Time) (title, note string) {
	checked := overviewChecked(t.checkedAt, now)
	if t.checking {
		checked = "Checking for updates…"
	}
	join := func(parts ...string) string {
		var out []string
		for _, p := range parts {
			if p != "" {
				out = append(out, p)
			}
		}
		return strings.Join(out, " · ")
	}
	switch state {
	case heroUpdate:
		return overviewPlural(t.runnable, "update ready", "updates ready"), join(checked, waitingNote(t))
	case heroRestart:
		name := strings.TrimSpace(info.OSName + " " + info.Staged.Version)
		if name == "" {
			name = "A new system image"
		}
		note := name + " is staged and applies when the computer restarts."
		if w := waitingNote(t); w != "" {
			note += " " + strings.ToUpper(w[:1]) + w[1:] + "."
		}
		return "Restart to finish", note
	case heroReview:
		if t.held == 0 {
			return overviewPlural(t.confirm, "firmware update", "firmware updates"), join("Each device updates after you confirm it", checked)
		}
		return overviewPlural(t.confirm+t.held, "update waits", "updates wait"), join("Held packages and firmware wait for you", checked)
	case heroUpToDate:
		switch {
		case t.checking:
			return "Checking for updates", ""
		case len(t.failed) > 0 && len(t.failed) == t.applicable:
			// Every check failed (offline, say): nothing is known.
			return "Could not check for updates", "Check now tries again"
		case len(t.failed) > 0:
			return "Some checks failed", join("Could not check "+strings.Join(t.failed, ", "), checked)
		case t.noSources:
			// No check can have run: there is nothing to ask.
			return "No update sources", "Nothing here can be checked for updates"
		case t.checkedAt.IsZero():
			// Nothing answered yet: "Up to date" would be a guess.
			return "Not checked yet", "Check now asks every source what is new"
		case len(t.unchecked) > 0:
			// Some answered, others never did: the answers do not cover all.
			return "Some sources not checked yet", join("Not checked: "+strings.Join(t.unchecked, ", "), checked)
		}
		return "Up to date", checked
	}
	return "", ""
}

// overviewSubtitle is the page header's line: the host, the system and its
// channel.
func overviewSubtitle(info SystemInfo) string {
	var parts []string
	if info.Hostname != "" {
		parts = append(parts, info.Hostname)
	}
	if info.OSName != "" {
		sys := info.OSName
		if info.Channel != "" {
			sys += ", " + info.Channel + " channel"
		}
		parts = append(parts, sys)
	}
	return strings.Join(parts, " · ")
}

// overviewImageLine is the hero's line under the name: the image, the kind
// of host and the kernel.
func overviewImageLine(info SystemInfo) string {
	var parts []string
	if info.ImageRef != "" {
		parts = append(parts, info.ImageRef)
	}
	if info.Kind != "" {
		parts = append(parts, info.Kind)
	}
	if info.Kernel != "" {
		parts = append(parts, "kernel "+info.Kernel)
	}
	return strings.Join(parts, " · ")
}

func (p *overviewPage) visible(page string) bool {
	_, ok := navigation.Resolve(page, navigation.VisibleItems(p.s.Env.Enabled))
	return ok
}

func (p *overviewPage) healthApp() (id, name string) {
	if p.healthResolved {
		return p.healthID, p.healthName
	}
	id = defaultHealthApp
	if g := p.s.Env.Group("system_page", "health_group"); g != nil && g.AppID != "" {
		id = g.AppID
	}
	return id, pageview.AppDisplayName(id)
}

func (p *overviewPage) loadHealthApp() {
	env := p.s.Env
	if !env.Enabled("system_page", "health_group") || env.DesktopApps == nil {
		return
	}
	group := env.Group("system_page", "health_group")
	ids := append([]string{}, defaultHealthApps...)
	if group != nil && len(group.AppIDs) != 0 && (len(group.AppIDs) != 1 || group.AppIDs[0] != "") {
		ids = append([]string{}, group.AppIDs...)
	} else if group != nil && group.AppID != "" {
		ids = []string{group.AppID}
	}
	list := env.DesktopApps
	p.healthResolved = true
	p.healthLoading = true
	go func() {
		apps, err := list()
		var id, name string
		if err == nil {
			for _, candidate := range ids {
				for _, app := range apps {
					if app.ID == strings.TrimSuffix(candidate, ".desktop")+".desktop" {
						id, name = candidate, app.Name
						break
					}
				}
				if id != "" {
					break
				}
			}
		} else {
			log.Printf("system monitor lookup: %v", err)
		}
		if id != "" && name == "" {
			name = pageview.AppDisplayName(id)
		}
		env.Post(func() { p.healthID, p.healthName, p.healthLoading = id, name, false })
	}()
}

func (p *overviewPage) openHealthApp() {
	id, _ := p.healthApp()
	p.s.Env.launchApp(p.launch, id)
}

func (p *overviewPage) state(t updateTally, info SystemInfo) heroState {
	// The window makes the page anew at each change of the job queue
	// (Env.Version), so the state reads the queue once, on purpose.
	busy := ui.Untrack(p.s.Env.Jobs.Busy)
	return heroStateOf(p.visible(navigation.Updates), busy, info.Staged.Present, t)
}

// The content widths, in DIPs, under which the Overview stacks: the hero's
// action goes under the system's name, and cards side by side go one under
// the other.
const (
	overviewStackHero  = 1000
	overviewStackCards = 960
)

// overviewContentWidth is the width the shell gives a page in a window
// width wide: the window less the rail and the page's padding, at most the
// shell's widest content.
func overviewContentWidth(width float32) float32 {
	return min(width-frostui.RailWidth-1-2*28, 1320)
}

// overviewLayout is what the window's width decides on the page: whether
// the hero and the card rows lay out side by side.
type overviewLayout struct {
	wideHero, wideCards bool
}

// cardRow lays cards side by side when wide, else one under the other.
func cardRow(wide bool, fn func()) {
	if wide {
		ui.Row().Style(s.Gap(frostui.SpaceL), s.Align(s.Stretch)).Children(fn)
		return
	}
	ui.Column().Style(s.Gap(18), s.Align(s.Stretch)).Children(fn)
}

// sideCard is a card that takes share of a wide row; in a stacked column
// it keeps its own height.
func sideCard(wide bool, share float32) ui.Element {
	card := frostui.Card()
	if wide {
		card = card.Style(s.Grow(share), s.Basis(0))
	}
	return card
}

// View draws the page. The window's width decides only the layout, so
// the page is made anew when the layout changes, not at every width.
func (p *overviewPage) View(entry EntryFocus) {
	size := ui.Current().Size()
	ui.DynamicOn(func() overviewLayout {
		width := overviewContentWidth(size.Get().Width)
		return overviewLayout{wideHero: width >= overviewStackHero, wideCards: width >= overviewStackCards}
	}, func(layout overviewLayout) { p.view(layout, entry) })
}

func (p *overviewPage) view(l overviewLayout, entry EntryFocus) {
	env := p.s.Env
	info := p.s.System.Info()
	tally := tallyUpdates(p.sources())
	state := p.state(tally, info)
	hero := env.Enabled("system_page", "bootc_status_group")
	wide := l.wideCards

	var actions func()
	if !hero {
		actions = func() { p.actionButtons(state, tally, entry) }
	}
	frostui.PageHeader("Overview", overviewSubtitle(info), actions)
	if hero {
		p.heroCard(info, tally, state, l.wideHero, entry)
	}
	p.figuresStrip(tally)

	hasDisk := func() bool { return p.s.Live.Disk().Total > 0 }
	if env.Enabled("system_page", "health_group") {
		cardRow(wide, func() {
			p.liveCard(wide)
			ui.Show(hasDisk, func() { p.diskCard(wide) })
		})
	} else {
		ui.Show(hasDisk, func() { cardRow(wide, func() { p.diskCard(wide) }) })
	}
	cardRow(wide, func() {
		if env.Enabled("system_page", "system_info_group") {
			p.detailsCard(info, wide)
		}
		p.activityCard(wide)
	})
}

func (p *overviewPage) heroCard(info SystemInfo, tally updateTally, state heroState, wide bool, entry EntryFocus) {
	frostui.Card().Style(s.Padding(22), s.Gap(18)).Children(func() {
		ui.Row().Style(s.Gap(18), s.Align(s.Center)).Children(func() {
			// frostyard's deep-blue panel, the Frostyard theme's card face,
			// in both themes: the pale snowflake reads on it in light and
			// dark alike. Its corners are the brand tile's (the theme's
			// Radius), its outline the accent's line.
			ui.Box().Style(s.Size(heroLogo, heroLogo), s.Radius(themeRadius()), s.Background(heroLogoFace()),
				s.BorderWidth(1), s.BorderColor(themeColor(func(t *ui.Theme) s.Color { return frostui.ToneLine(t, frostui.Accent) })), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				if bmp := overviewSnowflake(); bmp != nil {
					ui.Image(bmp).Style(s.Size(heroLogo-2, heroLogo-2)).Label("Snowflake")
				} else {
					// Sized to the tile, as frostui.IconTile sizes its
					// icon, not to the text.
					frostui.Icon("weather-snow").Style(s.FontSize(heroLogo*9/16), s.TextColor(s.Palette.Accent))
				}
			})
			ui.Column().Style(s.Grow(1), s.Gap(8), s.Align(s.Start)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					name := info.OSName
					if name == "" {
						name = "This computer"
					}
					frostui.Title(name).Style(s.SingleLine(true)).Role(ui.RoleHeading)
					if info.Channel != "" {
						frostui.Pill(info.Channel, frostui.Accent)
					}
					switch info.SecureBoot {
					case "on":
						frostui.IconPill("channel-secure", "Secure Boot", frostui.Success)
					case "off":
						frostui.IconPill("security-low", "Secure Boot off", frostui.Warning)
					}
				})
				if line := overviewImageLine(info); line != "" {
					frostui.Muted(line).Style(s.SingleLine(true))
				}
				p.deploymentChain(info)
			})
			if wide {
				p.heroStatus(info, tally, state, s.End, entry)
			}
		})
		if !wide && state != heroNone {
			frostui.RowDivider()
			p.heroStatus(info, tally, state, s.Start, entry)
		}
	})
}

// heroLogo is the side of the hero's snowflake tile, in DIPs.
const heroLogo = 64

// heroLogoFace is the snowflake tile's face: the Frostyard (dark) theme's
// card face, whatever the window's theme.
func heroLogoFace() s.Color {
	return frostui.ColorsOf(frostui.FrostyardTheme(true)).PanelFrom
}

// overviewSnowflake is ChairLift's snowflake, its application icon
// (data/icons/hicolor/scalable/apps/org.frostyard.ChairLift.svg) drawn
// once into a PNG: the hero shows it for the operating system.
//
//go:embed assets/chairlift-snowflake.png
var overviewSnowflakePNG []byte

var (
	overviewSnowflakeOnce sync.Once
	overviewSnowflakeBmp  *ui.Bitmap
)

// overviewSnowflake decodes the snowflake once; nil if it cannot.
func overviewSnowflake() *ui.Bitmap {
	overviewSnowflakeOnce.Do(func() {
		bmp, err := ui.DecodeBitmap(overviewSnowflakePNG)
		if err != nil {
			log.Printf("overview: the snowflake does not decode: %v", err)
			return
		}
		overviewSnowflakeBmp = bmp
	})
	return overviewSnowflakeBmp
}

// deploymentChain draws Rollback → Booted → Staged on an image-based host.
func (p *overviewPage) deploymentChain(info SystemInfo) {
	sys := p.s.System
	switch {
	case sys.DeploymentsLoading():
		frostui.Loading("Reading the deployments")
		return
	case sys.DeploymentsError() != "":
		frostui.Problem(sys.DeploymentsError())
		return
	case info.Kind == "":
		return
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Role(ui.RoleList).Label("Deployments").Children(func() {
		deploymentChip("Rollback", "document-revert", info.Rollback, false, rollbackEmpty(info)).Key("rollback")
		frostui.Icon("go-next").Style(s.TextColor(s.Palette.TextMuted)).Key("arrow1")
		deploymentChip("Booted", "object-select", info.Booted, true, "unknown").Key("booted")
		frostui.Icon("go-next").Style(s.TextColor(s.Palette.TextMuted)).Key("arrow2")
		deploymentChip("Staged", "folder-download", info.Staged, false, "nothing yet").Key("staged")
	})
	if e := sys.DeploymentsRefreshError(); e != "" {
		frostui.Problem("Showing the last known deployments: " + e)
	}
}

// deploymentChip is one deployment of the chain. The booted one is drawn
// in the accent: the kit's accent fill inside an accent hairline.
func deploymentChip(role, icon string, d Deployment, booted bool, empty string) ui.Element {
	bg := themeColor(func(t *ui.Theme) s.Color {
		if booted {
			return frostui.ToneFill(t, frostui.Accent)
		}
		return t.Background
	})
	border, iconColor := s.Palette.Border, s.Palette.TextMuted
	if booted {
		border, iconColor = s.Palette.Accent, s.Palette.Accent
	}
	version := d.Version
	if version == "" {
		version = d.Digest
	}
	if !d.Present || version == "" {
		version = empty
	}
	label := role + ": " + version
	if d.Pinned {
		label += ", pinned"
	}
	row := ui.Row().Style(s.Gap(10), s.Padding(8, 12), s.Radius(frostui.RadiusChip), s.Background(bg),
		s.BorderWidth(1), s.BorderColor(border), s.Align(s.Center), s.When(!d.Present, s.Opacity(0.55))).
		Role(ui.RoleListItem).Label(label)
	if d.Digest != "" {
		row = row.Tooltip(d.Digest)
	}
	return row.Children(func() {
		frostui.Icon(icon).Style(s.TextColor(iconColor))
		ui.Column().Style(s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				frostui.Caption(role)
				if d.Pinned {
					frostui.Icon("view-pin").Style(s.FontSize(textSize(11)), s.TextColor(s.Palette.TextMuted))
				}
			})
			frostui.Mono(version).Style(s.FontSize(textSize(13)), s.SingleLine(true))
		})
	})
}

// heroStatus draws the hero's end, or its foot when stacked: the state's
// headline and its actions, aligned to align.
func (p *overviewPage) heroStatus(info SystemInfo, tally updateTally, state heroState, align s.Alignment, entry EntryFocus) {
	if state == heroNone {
		return
	}
	env := p.s.Env
	end := align == s.End
	ui.Column().Style(s.Gap(8), s.Align(align), s.When(end, s.Shrink(0), s.MaxWidth(440))).Children(func() {
		if state == heroWorking {
			jobs := env.Jobs
			frostui.Muted("Working")
			ui.Text(func() string {
				if cur := jobs.Current(); cur != nil {
					return cur.Title
				}
				return "Starting…"
			}).Style(s.FontSize(textSize(18)), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.ProgressBar(jobs.BatchFraction).Style(s.Width(260)).Label("Progress of the running jobs")
			frostui.Muted(func() string {
				done, total := jobs.Batch()
				return fmt.Sprintf("Job %d of %d · output in the console", min(done+1, max(total, 1)), max(total, 1))
			}).Style(s.SingleLine(true))
			ui.Dynamic(func() {
				if cur := jobs.Current(); cur != nil && cur.Status != "" {
					frostui.Caption(cur.Status).Style(s.SingleLine(true), s.MaxWidth(360))
				}
			})
			return
		}
		title, note := heroText(state, info, tally, env.Now())
		ui.Text(title).Style(s.FontSize(textSize(22)), s.FontWeight(s.Bold), s.SingleLine(true))
		// Keep the action row in the same slot even when the note goes
		// away during a check: Dynamic restores focus by position.
		ui.Show(note != "", func() {
			frostui.Muted(func() string {
				p.s.Live.Revision()
				_, note := heroText(state, info, tally, env.Now())
				return note
			}).Style(s.TextAlign(align))
		})
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
			p.actionButtons(state, tally, entry)
		})
	})
}

// actionButtons are the hero's actions for a state; the page header shows
// them when the hero's group is off.
func (p *overviewPage) actionButtons(state heroState, tally updateTally, entry EntryFocus) {
	if state == heroNone || state == heroWorking {
		return
	}
	env := p.s.Env
	if p.visible(navigation.Updates) {
		check := frostui.LabeledButton("view-refresh", "Check now", false).Ref(&p.checkNow).
			Tooltip("Check every source for updates")
		BusyButton(check, func() bool { return tally.checking }, func() { p.s.CheckAll(); env.Changed() })
		entry.Offer(check)
	}
	review := "Review updates"
	if tally.held == 0 {
		review = "Review firmware"
	}
	switch state {
	case heroUpdate:
		frostui.LabeledButton("software-update-available", "Update everything", true).
			OnClick(func() { p.s.UpdateEverything(); env.Changed() })
	case heroRestart:
		if tally.confirm+tally.held > 0 {
			frostui.LabeledButton("go-next", review, false).OnClick(func() { env.Navigate(navigation.Updates) })
		}
	case heroReview:
		frostui.LabeledButton("go-next", review, true).OnClick(func() { env.Navigate(navigation.Updates) })
	}
}

// figures are the page summaries in the strip under the hero.
func (p *overviewPage) figures(t updateTally) []frostui.Figure {
	env := p.s.Env
	var figs []frostui.Figure
	if p.visible(navigation.Updates) {
		note, tone := "all current", frostui.Success
		switch {
		case t.items > 0:
			note, tone = "across "+overviewPlural(t.sources, "source", "sources"), frostui.Accent
		case t.noSources:
			note, tone = "no update sources", frostui.Neutral
		case t.checking:
			note, tone = "checking…", frostui.Neutral
		case len(t.failed) > 0 && len(t.failed) == t.applicable:
			note, tone = "could not check", frostui.Warning
		case len(t.failed) > 0:
			note, tone = "some checks failed", frostui.Warning
		case len(t.unchecked) == t.applicable:
			note, tone = "not checked yet", frostui.Neutral
		case len(t.unchecked) > 0:
			note, tone = "some not checked yet", frostui.Warning
		}
		figs = append(figs, frostui.Figure{Label: "Updates", Value: strconv.Itoa(t.items), Note: note, Tone: tone,
			OnClick: func() { env.Navigate(navigation.Updates) }})
	}
	if ps := p.s.Problems.Summary(); ps.Known && p.visible(navigation.Problems) {
		note, tone := "nothing needs you", frostui.Neutral
		switch {
		case ps.Attention > 0:
			note, tone = overviewPlural(ps.Attention, "needs attention", "need attention"), frostui.Danger
		case ps.Count == 0:
			note, tone = "all clear", frostui.Success
		}
		figs = append(figs, frostui.Figure{Label: "Problems", Value: strconv.Itoa(ps.Count), Note: note, Tone: tone,
			OnClick: func() { env.Navigate(navigation.Problems) }})
	}
	if fs := p.s.Features.Summary(); fs.Known && p.visible(navigation.Features) {
		figs = append(figs, frostui.Figure{Label: "Features on", Value: fmt.Sprintf("%d of %d", fs.On, fs.Total), Note: "system extensions",
			OnClick: func() { env.Navigate(navigation.Features) }})
	}
	return figs
}

// figuresStrip keeps the kit's page figures mounted across disk samples. Only
// the last cell needs reactive data; omit the strip if no figure can show.
func (p *overviewPage) figuresStrip(tally updateTally) {
	figs := p.figures(tally)
	disk := ui.NewMemo(p.diskFigure)
	hasDisk := func() bool { return disk.Get().free != "" }
	if len(figs) == 0 {
		ui.Show(hasDisk, func() { frostui.Figures(nil).Children(func() { p.diskFigureCell(disk) }) })
		return
	}
	frostui.Figures(figs).Children(func() {
		ui.Show(hasDisk, func() {
			ui.Box().Style(s.Width(1), s.Background(s.Palette.Border))
			p.diskFigureCell(disk)
		})
	})
}

// diskFigureCell matches the kit's Figure layout, with bindings for the value,
// note, and accessible name. The pinned kit's Figure fields are plain strings.
func (p *overviewPage) diskFigureCell(disk *ui.Memo[diskFigure]) {
	const label = "Free space"
	valueSize := textSize(23)
	cell := ui.Column().Style(s.Grow(1), s.Basis(0), s.Padding(4, 20), s.Gap(4))
	if p.visible(navigation.Maintenance) {
		cell.Role(ui.RoleButton).Focusable().Style(s.Cursor(s.CursorPointer)).
			Label(func() string { return label + ": " + disk.Get().free }).
			OnClick(func() { p.s.Env.Navigate(navigation.Maintenance) })
	}
	cell.Children(func() {
		frostui.Muted(label)
		ui.Text(func() string { return disk.Get().free }).Style(s.FontSize(valueSize), s.FontWeight(s.Bold),
			s.LetterSpacing(func() float32 { return -0.05 * valueSize() }), s.SingleLine(true))
		ui.Text(func() string { return disk.Get().note }).Style(s.FontSize(textSize(12)),
			s.TextColor(themeColor(func(t *ui.Theme) s.Color { return frostui.ToneColor(t, disk.Get().tone) })), s.SingleLine(true))
	})
}

// diskFigure describes what the strip shows, not raw statfs values.
type diskFigure struct {
	free, note string
	tone       frostui.Tone
}

func (p *overviewPage) diskFigure() diskFigure {
	d := p.s.Live.Disk()
	if d.Total == 0 {
		return diskFigure{}
	}
	tone := frostui.Neutral
	if d.UsedPercent() >= 90 {
		tone = frostui.Warning
	}
	return diskFigure{sysinfo.FormatBytes(d.Free), "of " + sysinfo.FormatBytes(d.Total) + " on " + d.Path, tone}
}

// liveCard is the health group's card: processor and memory over the last
// minute, and the button that opens the configured system monitor.
func (p *overviewPage) liveCard(wide bool) {
	live := p.s.Live
	id, app := p.healthApp()
	sideCard(wide, 2).Children(func() {
		frostui.CardHeader("Right now", "Processor and memory, last 60 seconds", func() {
			frostui.Pill("live", frostui.Success)
			if id != "" {
				frostui.LabeledButton("send-to", "Open "+app, false).
					Tooltip("Monitor processor, memory and system resources").OnClick(p.openHealthApp)
			}
		})
		ui.Row().Style(s.Gap(frostui.SpaceL), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() string {
				live.Revision()
				return fmt.Sprintf("CPU %.0f%%", live.Latest().CPU)
			}, func(label string) { frostui.Legend(frostui.Accent, label) })
			ui.DynamicOn(func() string {
				live.Revision()
				return fmt.Sprintf("Memory %.0f%%", live.Latest().Memory.UsedPercent())
			}, func(label string) { frostui.Legend(frostui.Warning, label) })
		})
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Start)).Children(func() {
			chartScale(liveChartHeight)
			ui.Dynamic(func() {
				live.Revision()
				// Memory first, so the processor's line and area draw over it.
				frostui.LiveChart("Processor and memory over the last minute", liveChartHeight,
					frostui.Series{Name: "Memory", Values: live.Memory(), Tone: frostui.Warning},
					frostui.Series{Name: "CPU", Values: live.CPU(), Tone: frostui.Accent}).Style(s.Grow(1))
			})
		})
	})
}

const liveChartHeight = 170

// chartScale labels LiveChart's grid lines (0, 25, 50, 75 and 100 %) at
// their heights, beside a chart height tall. The labels and their line
// height follow the text size; the chart's height does not.
func chartScale(height float32) {
	label := textSize(14) // a label's line height
	ui.Column().Style(s.Height(func() float32 { return height + label() }), s.MarginY(func() float32 { return -label() / 2 }),
		s.Justify(s.SpaceBetween), s.Align(s.End)).
		Children(func() {
			for i, l := range []string{"100%", "75%", "50%", "25%", "0%"} {
				frostui.Caption(l).Style(s.FontSize(textSize(11)), s.Height(label), s.SingleLine(true)).Key(i)
			}
		})
}

// diskCard shows the free space of the home directory's file system.
func (p *overviewPage) diskCard(wide bool) {
	env := p.s.Env
	sideCard(wide, 1).Children(func() {
		var trailing func()
		if p.visible(navigation.Maintenance) {
			trailing = func() {
				ui.Button("Free up space").OnClick(func() { env.Navigate(navigation.Maintenance) })
			}
		}
		frostui.CardHeader("Disk", "The file system of your home folder", trailing)
		ui.Row().Style(s.Grow(1), s.Gap(frostui.SpaceL), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(p.s.Live.Disk, func(d sysinfo.Disk) {
				used := d.UsedPercent()
				tone := frostui.Accent
				switch {
				case used >= 95:
					tone = frostui.Danger
				case used >= 80:
					tone = frostui.Warning
				}
				frostui.Gauge(float64(d.Used()), float64(d.Total), fmt.Sprintf("%.0f%%", used), "in use", tone, 132)
				ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
					ui.Text(sysinfo.FormatBytes(d.Free)+" free").Style(s.FontSize(textSize(20)), s.FontWeight(s.Bold), s.SingleLine(true))
					frostui.Muted(sysinfo.FormatBytes(d.Used()) + " used of " + sysinfo.FormatBytes(d.Total))
					frostui.Mono(d.Path).Style(s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		})
	})
}

// activityIcon is the icon of an activity entry's source.
func activityIcon(source string) string {
	switch source {
	case string(SourceImage):
		return "drive-harddisk-system"
	case string(SourceFeatures):
		return "application-x-addon"
	case string(SourceFlatpak), string(SourceBrew):
		return "package-x-generic"
	case string(SourceFirmware):
		return "application-x-firmware"
	case "maintenance":
		return "edit-clear-all"
	case "problems":
		return "dialog-warning"
	}
	return "object-select"
}

// activityCard lists what ChairLift itself changed, newest first.
func (p *overviewPage) activityCard(wide bool) {
	env := p.s.Env
	entries := env.Activity.Recent(5)
	sideCard(wide, 1).Children(func() {
		frostui.CardHeader("Recent activity", "What ChairLift changed on this computer", nil)
		if len(entries) == 0 {
			frostui.Empty("document-open-recent", "Nothing yet", "Updates, features and cleanups that ChairLift runs show here.")
			return
		}
		for i, e := range entries {
			ui.Row().Style(s.Gap(12), s.Align(s.Start)).Key(i).Children(func() {
				frostui.IconTile(activityIcon(e.Source), frostui.Accent, 30)
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					frostui.Strong(e.Title)
					if e.Detail != "" {
						frostui.Muted(e.Detail)
					}
				})
				frostui.Caption(func() string {
					p.s.Live.Revision()
					return activity.When(e.At, env.Now())
				}).Style(s.SingleLine(true))
			})
		}
	})
}

// overviewBuilt shows an image's build time in local time; a time it cannot
// read stays as bootc wrote it.
func overviewBuilt(ts string) string {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.Local().Format("2 Jan 2006, 15:04")
	}
	return ts
}

// computerRows are the System details card's facts of the machine and of
// the booted image (the old System page's Image, Built and Digest rows).
func computerRows(info SystemInfo, built string) []frostui.KeyValue {
	var rows []frostui.KeyValue
	add := func(key, value string, mono bool) {
		if value != "" {
			rows = append(rows, frostui.KeyValue{Key: key, Value: value, Mono: mono})
		}
	}
	add("Host name", info.Hostname, false)
	add("Model", info.Model, false)
	add("Kernel", info.Kernel, true)
	switch info.SecureBoot {
	case "on":
		add("Secure Boot", "On", false)
	case "off":
		add("Secure Boot", "Off", false)
	}
	add("Running", strings.TrimPrefix(info.Uptime, "up "), false)
	add("Image", info.ImageRef, true)
	if built != "" {
		add("Built", overviewBuilt(built), false)
	}
	add("Digest", info.Booted.Digest, true)
	add("Updates with", info.Kind, false)
	return rows
}

// detailsCard is the system_info_group's card: the machine's facts and the
// operating system's os-release, whose URLs open in the browser.
func (p *overviewPage) detailsCard(info SystemInfo, wide bool) {
	entries, ok := p.s.System.OSRelease()
	sideCard(wide, 2).Children(func() {
		frostui.CardHeader("System details", "This computer and its operating system", nil)
		ui.Row().Style(s.Gap(frostui.SpaceXL), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(frostui.SpaceS), s.Align(s.Stretch)).Children(func() {
				frostui.Caption("This computer")
				ui.DynamicOn(func() string {
					p.s.Live.Revision()
					return p.s.System.Info().Uptime
				}, func(uptime string) {
					facts := info
					facts.Uptime = uptime
					if rows := computerRows(facts, p.s.System.ImageBuilt()); len(rows) > 0 {
						frostui.KeyValues(rows, detailsStyle())
					} else {
						frostui.Muted("Not available")
					}
				})
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(frostui.SpaceS), s.Align(s.Stretch)).Children(func() {
				frostui.Caption("Operating system")
				osReleaseRows(entries)
				if !ok {
					frostui.Muted("Not available")
				}
			})
		})
	})
}

// detailsStyle is the System details card's KeyValues style: the kit's
// default rows, with the values at 13 DIPs, which KeyValues scales to the
// desktop's text size.
func detailsStyle() frostui.KeyValuesStyle {
	return frostui.KeyValuesStyle{KeyWidth: 120, Gap: 6, FontSize: 13}
}

// osReleaseRows draws os-release's fields as KeyValues does in
// detailsStyle, with the URL fields as links.
func osReleaseRows(entries []pageview.OSReleaseEntry) {
	st := detailsStyle()
	ui.Column().Style(s.Gap(st.Gap), s.Align(s.Stretch)).Children(func() {
		for i, e := range entries {
			ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Start)).Key(i).Children(func() {
				frostui.Muted(e.Title).Style(s.Width(st.KeyWidth))
				if e.IsURL {
					ui.Link(e.Value, e.Value).Style(s.FontSize(textSize(st.FontSize)))
					return
				}
				ui.Text(e.Value).Style(s.FontSize(textSize(st.FontSize)), s.Grow(1)).Selectable()
			})
		}
	})
}

// Commands are the Overview's palette entries. "Check for updates" is the
// window's.
func (p *overviewPage) Commands() []frostui.Command {
	env := p.s.Env
	var cmds []frostui.Command
	if p.visible(navigation.Updates) {
		t := tallyUpdates(p.sources())
		cmd := frostui.Command{ID: "update-everything", Title: "Update everything", Group: "Actions", Icon: "software-update-available",
			Hint: "upgrade all apps packages features system image", Run: p.s.UpdateEverything}
		switch {
		case env.Jobs.Busy():
			cmd.Disabled, cmd.Reason = true, "a job is running"
		case t.runnable == 0:
			cmd.Disabled, cmd.Reason = true, "nothing to update"
		}
		cmds = append(cmds, cmd)
	}
	if src := p.s.System.Source(); src != nil && src.Status().Available && len(src.Items()) > 0 {
		cmd := frostui.Command{ID: "stage-system-image", Title: "Stage the system update", Group: "Actions", Icon: "drive-harddisk-system",
			Hint: "bootc sysupdate image upgrade", Run: func() { src.Update(imageItemKey) }}
		if env.Jobs.Pending(string(SourceImage), imageItemKey) {
			cmd.Disabled, cmd.Reason = true, "staging"
		}
		cmds = append(cmds, cmd)
	}
	if id, app := p.healthApp(); env.Enabled("system_page", "health_group") && id != "" {
		cmds = append(cmds, frostui.Command{ID: "open-health-app", Title: "Open " + app, Group: "Actions", Icon: "send-to",
			Hint: "system monitor performance processor memory", Run: p.openHealthApp})
	}
	return cmds
}

// Badge is none: the Overview sums the others up.
func (p *overviewPage) Badge() (string, frostui.Tone) { return "", frostui.Neutral }
