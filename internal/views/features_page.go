package views

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/phonelink"
	"github.com/frostyard/chairlift/internal/views/featurestatus"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// featuresBlurb says what features are, under the page's title.
const featuresBlurb = "extra apps and tools you can turn on or off"

// featureIcons are the icons of the features Snow Linux ships, by feature
// name. A feature not listed gets the generic add-on icon.
var featureIcons = map[string]string{
	"docker":        "package-x-generic",
	"podman":        "package-x-generic",
	"incus":         "computer",
	"k3s":           "network-workgroup",
	"tailscale":     "network-vpn",
	"dev":           "applications-engineering",
	"debdev":        "applications-engineering",
	"nix":           "applications-engineering",
	"vscode":        "applications-engineering",
	"code-server":   "applications-engineering",
	"coder":         "applications-engineering",
	"1password":     "dialog-password",
	"1password-cli": "dialog-password",
	"bitwarden":     "dialog-password",
	"himmelblau":    "avatar-default",
	"moonlight":     "input-gaming",
	"sunshine":      "input-gaming",
	"localsend":     "send-to",
	"maild":         "mail-unread",
	"readd":         "application-rss+xml",
	"notesd":        "x-office-document",
	"obsidian":      "x-office-document",
	"voxtype":       "audio-input-microphone",
}

// featureIcon is the icon of the feature called name.
func featureIcon(name string) string {
	if icon, ok := featureIcons[name]; ok {
		return icon
	}
	return "application-x-addon"
}

// featureTitle uses written copy when present, otherwise updex's description
// or, failing that, the feature ID.
func featureTitle(row featureRow) string {
	if row.Copy.Name != "" {
		return row.Copy.Name
	}
	if title := strings.TrimSpace(pageview.Feature(row.Name, row.Description).Title); title != "" {
		return title
	}
	return row.Name
}

// featureDescription is the line that says what a feature is: its
// description, or nothing when it has none or only repeats the name.
func featureDescription(row featureRow) string {
	d := strings.TrimSpace(row.Description)
	if strings.EqualFold(d, row.Name) {
		return ""
	}
	return d
}

// featureRowText prefers the written name and summary. Without them, split
// updex's description if it separates the product and purpose, or keep
// the whole phrase with the ID below.
func featureRowText(row featureRow) (title, subline string) {
	if row.Copy.Name != "" {
		return row.Copy.Name, row.Copy.Summary
	}
	title = featureTitle(row)
	if featureDescription(row) == "" {
		return title, ""
	}
	if name, detail, ok := strings.Cut(title, " — "); ok {
		if name, detail = strings.TrimSpace(name), strings.TrimSpace(detail); name != "" && detail != "" {
			return name, detail
		}
	}
	if len(title) > len(row.Name) && title[len(row.Name)] == ' ' &&
		strings.EqualFold(title[:len(row.Name)], row.Name) {
		return title[:len(row.Name)], strings.TrimSpace(title[len(row.Name):])
	}
	return title, row.Name
}

// featureLabel is what assistive technology calls a feature's switch:
// its written name, or the old label made from the ID and description.
func featureLabel(row featureRow) string {
	if row.Copy.Name != "" {
		return row.Copy.Name
	}
	if d := featureDescription(row); d != "" {
		return row.Name + ", " + d
	}
	return row.Name
}

// featureLine turns a row subtitle into the line under the row's title:
// featurestatus starts its subtitles with the feature's name, which the
// row already shows, and gives a feature that is up to date as its
// version, which the row shows in its own column. version is that version,
// "" when the subtitle has none.
func featureLine(name, subtitle string) (line, version string) {
	s := strings.TrimPrefix(subtitle, name+" — ")
	if len(s) > 1 && s[0] == 'v' && s[1] >= '0' && s[1] <= '9' {
		return "Up to date", s[1:]
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s, ""
	}
	return string(unicode.ToUpper(r)) + s[size:], ""
}

// featuresView is the Features page: a chip per feature that is on, and
// a list with each feature's details, version, update and switch.
type featuresView struct {
	f       *Features
	system  *System
	phone   phoneLink
	details map[string]*featureDetails
	// Rebuilds can move rows, and a confirmation can outlive the switch
	// that opened it. Track focus by feature and control, not position.
	returnTo    featureControl
	focused     featureControl
	focusedEl   ui.Element
	retryEl     ui.Element
	retryReturn bool
	// The update button that last had the focus: the feature of a row's
	// button, or "" for the header's.
	updateOf     string
	updateEl     ui.Element
	updateReturn bool
	// The first feature that had an update when the header's button was
	// pressed. Its row takes the focus when that button goes.
	headerFirst string
}

type featurePart uint8

const (
	featureSwitch featurePart = iota
	featureChip
	featureDisclosure
	featureDocLink
	featureProjectLink
	featureLicenseLink
)

type featureControl struct {
	name string
	part featurePart
}

// The open state belongs to the feature, not the rebuilt row.
type featureDetails struct {
	open    *ui.Signal[bool]
	trigger ui.Element
}

func (p *featuresView) detailsOf(name string) *featureDetails {
	if p.details == nil {
		p.details = make(map[string]*featureDetails)
	}
	d := p.details[name]
	if d == nil {
		d = &featureDetails{open: ui.NewSignal(false)}
		p.details[name] = d
	}
	return d
}

// NewFeaturesPage returns the Features page.
func NewFeaturesPage(s *Store) Page {
	return &featuresView{f: s.Features, system: s.System,
		phone: phoneLink{env: s.Env, read: phonelink.Read, set: phonelink.Set}}
}

// View makes the page.
func (p *featuresView) View(entry EntryFocus) {
	f := p.f
	if entry != nil {
		p.clearFocusReturn() // A newly entered page uses its entry target.
	}
	if p.returnTo.name == "" && ui.Untrack(p.focusedEl.Focused) {
		p.returnTo = p.focused
	}
	p.updateReturn = p.updateReturn || ui.Untrack(p.updateEl.Focused)
	if p.returnTo.name == "" && p.updateReturn && !p.offersUpdate() {
		// The update worked and took its button away.
		p.returnTo = featureControl{cmp.Or(p.updateOf, p.headerFirst), featureSwitch}
	}
	focus := p.returnTo
	if row, ok := f.row(focus.name); ok {
		switch focus.part {
		case featureChip:
			if !f.countedOn(row) {
				focus.part = featureSwitch
			}
		case featureDocLink, featureProjectLink, featureLicenseLink:
			if !slices.ContainsFunc(featureRowLinks(row), func(link featureDetailLink) bool { return link.part == focus.part }) {
				focus.part = featureDisclosure
			}
		}
	}
	p.retryReturn = p.retryReturn || ui.Untrack(p.retryEl.Focused)
	retryFinished := p.retryReturn && f.listErr == ""
	p.retryEl = ui.Element{}
	if p.returnTo.name != "" || p.retryReturn || p.updateReturn {
		// Posts can rebuild several times before layout. Keep the
		// request through those builds but not into the next frame.
		ui.AfterFrame(p.clearFocusReturn)
	}
	subtitle := strings.ToUpper(featuresBlurb[:1]) + featuresBlurb[1:]
	if f.available() && f.loaded {
		subtitle = fmt.Sprintf("%d of %d on · %s", f.onCount(), len(f.features), featuresBlurb)
	}
	ui.Column().Style(s.Gap(frostui.SpaceXS), s.Align(s.Stretch)).Children(func() {
		frostui.PageHeader("Features", subtitle, func() { p.actions(entry, retryFinished) })
		ui.Show(f.showUpdateNotice(), func() {
			frostui.Muted(featureReceiptNote).Style(s.Wrap(true), s.AlignSelf(s.End))
		})
		if guide := softwareGuide(f.env, p.system); guide != "" {
			softwareGuideLink(p.f.env, guide).Style(s.FontSize(textSize(12.5)), s.AlignSelf(s.Start))
		}
	})

	p.phone.view()

	switch {
	case !f.enabled():
		frostui.Card().Children(func() {
			frostui.Empty("application-x-addon", "Features are turned off", "The configuration turns off the features group.")
		})
	case f.probed && f.missing:
		p.empty("Feature Manager Not Available", "System features are not configured on this system", retryFinished)
	case !f.loaded && f.listErr != "":
		frostui.Card().Children(func() {
			frostui.Problem("Error: " + f.listErr)
			ui.Row().Children(func() { p.retry(entry) })
		})
	case !f.loaded:
		frostui.Card().Children(func() {
			frostui.Loading("Loading features…")
		})
	case len(f.features) == 0:
		p.empty("No features available", "This image offers no system extensions.", retryFinished)
	default:
		ui.Show(f.listErr != "", func() {
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
				frostui.Banner(frostui.Danger, "dialog-warning", "Could not list the features again: "+f.listErr, "", nil, nil).Style(s.Grow(1))
				p.retry(entry)
			})
		})
		p.onNow(focus)
		p.list(focus)
	}
}

func (p *featuresView) clearFocusReturn() {
	p.returnTo = featureControl{}
	p.retryReturn = false
	p.updateReturn = false
}

// empty can receive focus when a successful retry provides no header action.
func (p *featuresView) empty(title, body string, focus bool) {
	card := frostui.Card()
	if focus {
		card.Role(ui.RoleGroup).Label(title).TabStop(false).AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	card.Children(func() { frostui.Empty("application-x-addon", title, body) })
}

// checkButton keeps both checks and retries in the tab order while busy.
func (p *featuresView) checkButton(button ui.Element) ui.Element {
	return BusyButton(button, func() bool { return p.f.loading || p.f.checking }, p.then(p.checkUpdates))
}

func (p *featuresView) retry(entry EntryFocus) {
	retry := p.checkButton(ui.Button("Try again")).Ref(&p.retryEl)
	entry.Offer(retry)
	if p.retryReturn {
		retry.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
}

// checkUpdates uses the same announcement tracker as the all-source check.
// Keep the source even when a failed listing prevents it appearing in Updates.
func (p *featuresView) checkUpdates() {
	f := p.f
	f.env.startUpdateCheck(updateCheck{
		id:      SourceFeatures,
		start:   "Checking features for updates…",
		sources: func() []UpdateSource { return []UpdateSource{f.Source()} },
		result: func([]UpdateSource) string {
			switch {
			case f.listErr != "":
				return "Could not list the features."
			case !f.available():
				return "Feature Manager Not Available"
			default:
				return f.groupDescription()
			}
		},
	})
}

// actions are the header's buttons.
func (p *featuresView) actions(entry EntryFocus, focus bool) {
	f := p.f
	if !f.available() || !f.loaded || len(f.features) == 0 {
		return
	}
	checking := f.loading || f.checking
	label := "Check for updates"
	if checking {
		label = "Checking…"
	}
	check := p.checkButton(frostui.LabeledButton("view-refresh", label, false).Label("Check for updates"))
	entry.Offer(check)
	if focus {
		check.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	if rows := f.updatable(); len(rows) > 0 {
		label := "Update features"
		if f.updating() {
			label = "Updating…"
		}
		first := rows[0].Name
		p.updateButton(frostui.LabeledButton("software-update-available", label, true).Label("Update features"), "", func() {
			p.headerFirst = first
			f.UpdateAll()
		})
	}
}

// updateButton makes el, the button of the feature of ("" for the header's),
// start the features update with press. It stays focusable while the update
// runs: a disabled button would lose the keyboard focus, and the password
// dialog would then return it to no control.
func (p *featuresView) updateButton(el ui.Element, of string, press func()) {
	// MyGo can report a button focused again after a redraw, so note only
	// which button it is here, nothing that the page shows by then.
	BusyButton(el, p.f.updating, p.then(press)).OnFocus(func(focused bool) {
		if focused {
			p.updateOf, p.updateEl = of, el
		}
	})
}

// offersUpdate reports whether the page still has the update button that last
// had the focus.
func (p *featuresView) offersUpdate() bool {
	if p.updateOf == "" {
		return len(p.f.updatable()) > 0
	}
	row, ok := p.f.row(p.updateOf)
	return ok && p.f.rowOffersUpdate(row)
}

// onNow shows the features included in the "on" count. Chips only navigate.
func (p *featuresView) onNow(focus featureControl) {
	ui.Column().Style(s.Gap(frostui.SpaceXS), s.Align(s.Stretch)).Children(func() {
		frostui.Strong("On now").Role(ui.RoleHeading)
		if p.f.onCount() == 0 {
			message := "No features from the list below are on."
			if !slices.ContainsFunc(p.f.features, func(row featureRow) bool { return row.On }) {
				message += " Turn one on there."
			}
			frostui.Muted(message).Style(s.Wrap(true))
			return
		}
		ui.Row().Style(s.Gap(frostui.SpaceXS), s.Wrap(true), s.Align(s.Center)).Children(func() {
			for _, row := range p.f.features {
				if p.f.countedOn(row) {
					p.chip(row, focus)
				}
			}
		})
	})
}

func (p *featuresView) chip(row featureRow, focus featureControl) {
	title, _ := featureRowText(row)
	chip := ui.ButtonBase().Key("chip:"+row.Name).Label("Show "+title+" details").
		Style(s.Gap(frostui.SpaceXS), s.Padding(frostui.SpaceXS, frostui.SpaceS), s.Radius(frostui.RadiusChip),
			s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface),
			s.MaxWidth(s.Fill), s.MinWidth(0), s.Hover(s.Background(s.Palette.SurfaceHover))).
		Children(func() {
			frostui.Icon(featureIcon(row.Name)).Style(s.NoShrink(true))
			frostui.Strong(title).Style(s.MinWidth(0), s.Wrap(true))
		})
	chip.OnClick(func() {
		d := p.detailsOf(row.Name)
		d.open.Set(true)
		d.trigger.Focus(ui.FocusOptions{FocusVisible: true})
	})
	p.trackFeatureFocus(chip, featureControl{row.Name, featureChip}, focus)
}

// askSwitch requests focus back only for the switch that opened the question.
func (p *featuresView) askSwitch(name string, want bool) {
	p.f.askToggle(name, want, func() { p.returnTo = featureControl{name, featureSwitch} })
}

func (p *featuresView) trackFeatureFocus(el ui.Element, control, focus featureControl) {
	el.OnFocus(func(focused bool) {
		if focused {
			p.focused, p.focusedEl = control, el
		}
	})
	if control == focus {
		el.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
}

// version is the version a row shows: the listing's, or the one the check
// agreed on.
func (p *featuresView) version(row featureRow, status featurestatus.Status, ok bool) string {
	if row.Version != "" {
		return row.Version
	}
	if !ok {
		return ""
	}
	if status.Held {
		return status.Version
	}
	_, v := featureLine(row.Name, status.Subtitle)
	return v
}

// list makes the card with a row per feature.
func (p *featuresView) list(focus featureControl) {
	f := p.f
	frostui.Card().Style(s.Gap(0), s.Padding(6, 18)).Children(func() {
		ui.Column().Style(s.Gap(frostui.SpaceXS), s.Padding(frostui.SpaceS, 0, frostui.SpaceM, 0)).Children(func() {
			frostui.CardHeader("All features", f.groupDescription(), nil)
			ui.Show(f.Source().Status().Restart, restartGuidance)
		})
		for _, row := range f.features {
			frostui.RowDivider().Key("divider:" + row.Name)
			p.listRow(row, focus).Key("row:" + row.Name)
		}
	})
}

// listRow makes one feature of the list.
func (p *featuresView) listRow(row featureRow, focus featureControl) ui.Element {
	f := p.f
	title, subline := featureRowText(row)
	details := p.detailsOf(row.Name)
	busy := f.busy(row.Name)
	status, checked := f.status(row.Name)
	subtitle := f.subtitle(row.Name)
	if checked && status.Held && !row.On {
		// A hold is shown for a feature that is on; a feature that is off
		// keeps its quiet row.
		subtitle = f.baseSubtitles[row.Name]
	}
	line, _ := featureLine(row.Name, subtitle)
	return ui.Column().Children(func() {
		var disclosure *ui.CollapsibleParts
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(frostui.SpaceXS, 0), s.Align(s.Center)).Children(func() {
			disclosure = ui.CollapsibleBase(details.open)
			tone := frostui.Neutral
			if row.On {
				tone = frostui.Accent
			}
			// MyGo exposes the disclosure as one control, not its text
			// children. Give it the same catalog and status lines it draws.
			details.trigger = disclosure.Trigger.Label(title+" details").Description(subline).Description(line).
				Style(s.Grow(1), s.Basis(0), s.Align(s.Center), s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceXS),
					s.Radius(frostui.RadiusChip), s.Hover(s.Background(s.Palette.SurfaceHover))).
				Children(func() {
					ui.Dynamic(func() {
						icon := "go-next"
						if details.open.Get() {
							icon = "go-down"
						}
						frostui.Icon(icon).Style(s.NoShrink(true))
					})
					frostui.IconTile(featureIcon(row.Name), tone, 32)
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
						frostui.Strong(title).Style(s.Wrap(true))
						if subline != "" {
							frostui.Muted(subline).Style(s.Wrap(true))
						}
						if line != "" {
							lineTone := frostui.Neutral
							switch {
							case checked && status.WaitingForImage:
								lineTone = frostui.Warning
							case checked && status.HasUpdate:
								lineTone = frostui.Accent
							}
							frostui.Toned(line, lineTone).Style(s.Wrap(true))
						}
					})
				})
			p.trackFeatureFocus(details.trigger, featureControl{row.Name, featureDisclosure}, focus)
			frostui.Mono(p.version(row, status, checked)).Style(s.TextColor(s.Palette.TextMuted), s.Width(110), s.SingleLine(true)).TooltipTruncated()
			ui.Row().Style(s.Width(170), s.Gap(frostui.SpaceS), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				// A stable slot before the switch keeps positional focus when
				// the update action appears or goes away in a reload.
				ui.Show(f.rowOffersUpdate(row), func() {
					label := "Update"
					if f.updating() {
						label = "Updating…"
					}
					p.updateButton(ui.Button(label).Label("Update "+featureTitle(row)).Tooltip("Updates every feature that is on"),
						row.Name, f.UpdateAll)
				})
				// Keep a focusable switch while the job runs. Its state
				// still follows the listing, not the attempted change.
				listed := row.On
				on := ui.NewSignal(listed)
				sw := ui.Switch(on, "").Label(featureLabel(row)).Disabled(row.Masked)
				p.trackFeatureFocus(sw.Busy(busy), featureControl{row.Name, featureSwitch}, focus)
				if busy {
					ui.Spinner().Label("Working on " + title)
				}
				if row.Masked {
					sw.Tooltip("This computer's settings keep this feature off")
				}
				sw.OnChange(func() {
					want := on.Peek()
					on.Set(listed)
					p.askSwitch(row.Name, want)
				})
			})
		})
		ui.Show(f.notice.switchFor == row.Name && !busy, func() {
			frostui.Muted(fmt.Sprintf(featureEnableNote, title)).Style(s.Wrap(true), s.AlignSelf(s.End))
		})
		disclosure.Panel(func(panel ui.Element) {
			panel.Style(s.Padding(0, frostui.SpaceS, frostui.SpaceM, frostui.SpaceL), s.Gap(frostui.SpaceXS))
			links := featureRowLinks(row)
			if row.Copy.Name != "" {
				frostui.Muted(row.Copy.Description).Style(s.Wrap(true))
				if len(row.Copy.Programs) != 0 {
					frostui.Muted("Programs: " + strings.Join(row.Copy.Programs, ", ")).Style(s.Wrap(true))
				}
			}
			if row.Copy.Name != "" || subline != row.Name || len(links) == 0 {
				frostui.Muted("Feature ID: " + row.Name).Style(s.Wrap(true))
			}
			for _, link := range links {
				el := p.f.env.ExternalLink(link.label, link.target).Key(link.label).Label(title+" "+strings.ToLower(link.label)).
					Style(s.Underline(true), s.Wrap(true), s.AlignSelf(s.Start))
				p.trackFeatureFocus(el, featureControl{row.Name, link.part}, focus)
			}
		})
	})
}

type featureDetailLink struct {
	part          featurePart
	label, target string
}

func featureRowLinks(row featureRow) []featureDetailLink {
	if row.Copy.Name == "" {
		if target, label := featureLink(row.Documentation); target != "" {
			return []featureDetailLink{{featureDocLink, label, target}}
		}
		return nil
	}
	// The catalogue reader already validates the URL for each known kind.
	links := row.Copy.Links
	var result []featureDetailLink
	for _, link := range []featureDetailLink{
		{featureProjectLink, "Project website", links.Project},
		{featureDocLink, "Documentation", links.Documentation},
		{featureLicenseLink, "License", links.License},
	} {
		if link.target != "" {
			result = append(result, link)
		}
	}
	return result
}

// A legacy catalog can link to a website, not to commands, local files or arbitrary
// URI schemes. Do not open anything until the user activates the link.
func featureLink(raw string) (target, label string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", ""
	}
	label = "Documentation"
	if strings.EqualFold(u.Host, "frostyard.org") && (u.EscapedPath() == "" || u.EscapedPath() == "/") &&
		!u.ForceQuery && u.RawQuery == "" && u.Fragment == "" {
		label = "Frostyard website"
	}
	return u.String(), label
}

// Commands are the page's palette entries: turn each feature on or off
// (they ask first), check for updates and update.
func (p *featuresView) Commands() []frostui.Command {
	f := p.f
	if !f.available() || !f.loaded {
		return nil
	}
	cmds := make([]frostui.Command, 0, len(f.features)+2)
	check := frostui.Command{ID: "features.check", Title: "Check features for updates", Group: "Features", Icon: "view-refresh", Hint: "updex sysext", Run: p.checkUpdates}
	if f.loading || f.checking {
		check.Disabled, check.Reason = true, "Checking"
	}
	update := frostui.Command{ID: "features.update", Title: "Update features", Group: "Features", Icon: "software-update-available", Hint: "updex sysext", Run: f.UpdateAll}
	switch {
	case f.updating():
		update.Disabled, update.Reason = true, "Updating"
	case len(f.updatable()) == 0:
		update.Disabled, update.Reason = true, "No updates"
	}
	cmds = append(cmds, check, update)
	for _, row := range f.features {
		if row.Masked {
			continue
		}
		name, on := row.Name, !row.On
		title, _ := featureRowText(row)
		verb := "Turn on "
		if row.On {
			verb = "Turn off "
		}
		cmd := frostui.Command{
			ID:    "features.toggle." + row.Name,
			Title: verb + title,
			Group: "Features",
			Icon:  featureIcon(row.Name),
			Hint:  row.Name,
			Run:   func() { f.AskToggle(name, on) },
		}
		if f.busy(row.Name) {
			cmd.Disabled, cmd.Reason = true, "Working"
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

// Badge is the number of features with an update.
func (p *featuresView) Badge() (string, frostui.Tone) {
	f := p.f
	if !f.available() {
		return "", frostui.Neutral
	}
	if n := len(f.updatable()); n > 0 {
		return strconv.Itoa(n), frostui.Accent
	}
	return "", frostui.Neutral
}

// Extra describes the feature update on the Updates page and names the
// features waiting for a newer OS image.
func (src *featureSource) Extra() {
	f := src.f
	if !f.available() {
		return
	}
	ui.Show(f.showUpdateNotice(), func() { frostui.Muted(featureReceiptNote).Style(s.Wrap(true)) })
	if len(f.updatable()) > 0 {
		frostui.Muted("One update covers all features that are on. Changes can take effect right away.").Style(s.Wrap(true))
	}
	var waiting []string
	for _, row := range f.features {
		if status, ok := f.status(row.Name); ok && status.WaitingForImage {
			waiting = append(waiting, row.Name)
		}
	}
	if len(waiting) > 0 {
		frostui.Toned("Waiting for a newer OS image: "+strings.Join(waiting, ", "), frostui.Warning).Style(s.Wrap(true))
	}
}

// then returns fn followed by a rebuild of the page, for a handler that
// changes the page's plain state.
func (p *featuresView) then(fn func()) func() {
	return func() {
		fn()
		p.f.env.Changed()
	}
}
