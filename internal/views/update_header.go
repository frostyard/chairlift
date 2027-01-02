package views

import (
	"fmt"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/views/pageview"
)

// updateFacts are what is known now about the updates. They are the only input
// of the update header, which the Updates page, the Overview and the
// Features card share.
type updateFacts struct {
	sources              int
	checking, running    bool
	restart, shutdown    bool
	ready, held, waiting int
	// unanswered names each source that cannot show that its last check
	// covered everything.
	unanswered        []string
	notChecked        []string
	brewUntrustedTaps []string
	brewTapCheckOff   bool
	// brewUnchecked is whether Homebrew belongs to another account: it is no
	// source then, but nothing says that its packages are up to date.
	brewUnchecked bool
	// checkedAt is the oldest CheckedAt of the sources whose check worked.
	checkedAt time.Time
	// undated is whether something counted here is from an earlier check than
	// checkedAt can tell: then the header names no time.
	undated bool
	// deferred reports a deferral not superseded by a check on an applicable
	// image source.
	deferred bool
}

func updateFactsOf(srcs []UpdateSource) updateFacts {
	var f updateFacts
	for _, src := range srcs {
		st := src.Status()
		if !st.Available {
			continue
		}
		f.sources++
		f.restart = f.restart || st.Restart || st.RollbackQueued
		if st.Running {
			f.running = true
			continue // This run supersedes the system image's previous result.
		}
		f.checking = f.checking || st.Checking
		f.shutdown = f.shutdown || st.Shutdown
		before := f.ready + f.held + f.waiting
		f.held += st.Held
		f.waiting += st.Waiting
		for _, it := range src.Items() {
			switch {
			case it.Held:
				f.held++
			case !it.Look:
				f.ready++
			}
		}
		f.brewUntrustedTaps = append(f.brewUntrustedTaps, st.BrewUntrustedTaps...)
		f.brewTapCheckOff = f.brewTapCheckOff || st.BrewTapCheckOff
		f.deferred = f.deferred || (st.Deferred && !st.Restart && !st.RollbackQueued)
		if st.RollbackQueued && st.Err == "" {
			continue // A queued return is not an unanswered update check.
		}
		failed := st.Err != "" || st.Unknown || updatesUnchecked(st)
		if (failed || st.CheckedAt.IsZero()) && f.ready+f.held+f.waiting > before {
			f.undated = true
		}
		if failed {
			// A running check replaces what the last one could not say.
			if !st.Checking {
				if st.NotChecked {
					f.notChecked = append(f.notChecked, src.Title())
				} else {
					f.unanswered = append(f.unanswered, src.Title())
				}
			}
			continue
		}
		if len(st.Unanswered) > 0 && !st.Checking {
			f.unanswered = append(f.unanswered, src.Title()+" ("+strings.Join(st.Unanswered, ", ")+")")
		}
		if !st.CheckedAt.IsZero() && (f.checkedAt.IsZero() || st.CheckedAt.Before(f.checkedAt)) {
			f.checkedAt = st.CheckedAt
		}
	}
	return f
}

// parts are the true facts but the time, in the header's order.
func (f updateFacts) parts() []string {
	var parts []string
	if f.running {
		parts = append(parts, strings.ToLower(imageRunningText))
	}
	if f.checking {
		parts = append(parts, "checking…")
	}
	switch {
	case f.shutdown:
		// Turning the computer off and on is a restart too.
		parts = append(parts, "shut down to finish")
	case f.restart:
		parts = append(parts, "restart to finish")
	}
	for _, n := range []struct {
		count int
		word  string
	}{{f.ready, "ready"}, {f.held, "held"}, {f.waiting, "waiting"}} {
		if n.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n.count, n.word))
		}
	}
	if len(f.unanswered) > 0 {
		parts = append(parts, "could not check "+strings.Join(f.unanswered, ", "))
	}
	if len(f.notChecked) > 0 {
		text := "not checked yet"
		if len(f.notChecked) < f.sources {
			text += ": " + strings.Join(f.notChecked, ", ")
		}
		parts = append(parts, text)
	}
	if trust := f.brewTrustPart(); trust != "" {
		parts = append(parts, trust)
	}
	if f.brewUnchecked {
		parts = append(parts, "Homebrew not checked")
	}
	if f.deferred {
		parts = append(parts, "scheduled update put off")
	}
	return parts
}

const brewTapsOff = "Homebrew tap checks are off; run brew trust --help in a terminal"

func (f updateFacts) brewTrustPart() string {
	switch n := len(f.brewUntrustedTaps); {
	case n == 1:
		return "Homebrew: " + f.brewUntrustedTaps[0] + " is not trusted"
	case n > 1:
		return fmt.Sprintf("%d Homebrew taps are not trusted", n)
	case f.brewTapCheckOff:
		return brewTapsOff
	default:
		return ""
	}
}

func (f updateFacts) brewTrustShort() string {
	if n := len(f.brewUntrustedTaps); n > 0 {
		return pageview.BrewCount(n, "untrusted tap", "untrusted taps")
	}
	return "tap checks off"
}

// current reports whether every source answered for everything it covers and
// nothing is left to do.
func (f updateFacts) current() bool { return f.sources > 0 && len(f.parts()) == 0 }

// words are the header's first part, which the Overview shows as its
// headline, and the rest.
func (f updateFacts) words(now time.Time) (lead, rest string) {
	parts := f.parts()
	switch {
	case len(parts) > 0:
	case f.sources == 0:
		return "No update source applies to this computer", ""
	default:
		parts = []string{"everything is up to date"}
	}
	// Beside an unchecked Homebrew the time is that of the rest, so all of the
	// rest must have answered.
	restMissed := f.brewUnchecked && len(f.unanswered)+len(f.notChecked) > 0
	if !f.running && !f.checking && !f.undated && !restMissed && !f.checkedAt.IsZero() {
		checked := strings.TrimPrefix(pageview.LastChecked(f.checkedAt, now, time.Local), "Last ")
		if f.brewUnchecked {
			checked = "the rest " + checked
		}
		parts = append(parts, checked)
	}
	return strings.ToUpper(parts[0][:1]) + parts[0][1:], strings.Join(parts[1:], " · ")
}

// line is words as one line.
func (f updateFacts) line(now time.Time) string {
	lead, rest := f.words(now)
	if rest == "" {
		return lead
	}
	return lead + " · " + rest
}

// updateHeader is the one line that says how the updates of srcs stand.
func updateHeader(srcs []UpdateSource, now time.Time) string {
	return updateFactsOf(srcs).line(now)
}

// pageFacts are the facts of the Overview and the Updates page, so that the two
// say the same: those of srcs, a deployment waiting for restart even when
// its update source is off, and a Homebrew that this account
// cannot check.
func (e *Env) pageFacts(srcs []UpdateSource) updateFacts {
	f := updateFactsOf(srcs)
	if e.imageState != nil {
		running, restart := e.imageState()
		f.running = f.running || running
		f.restart = f.restart || restart
	}
	f.brewUnchecked = e.brewUnchecked != nil && e.brewUnchecked()
	return f
}

// pageHeader is the header line of pageFacts, shown and spoken.
func (e *Env) pageHeader(srcs []UpdateSource) string {
	facts := e.pageFacts(srcs)
	j := e.Jobs.currentImage()
	if j == nil || !facts.running {
		return facts.line(e.Now())
	}
	// Use the live phase in place of the generic stager status. The
	// queue's title is available before its first progress message.
	phase := j.Status
	if phase == "" {
		phase = j.Title
	}
	_, rest := facts.words(e.Now())
	if rest != "" {
		if strings.HasSuffix(phase, ".") {
			return phase + " " + strings.ToUpper(rest[:1]) + rest[1:]
		}
		return phase + " · " + rest
	}
	return phase
}

// short is the first fact without names, for the narrow places: a stage of
// the update run and the Overview's figure.
func (f updateFacts) short() string {
	switch parts := f.parts(); {
	case f.current():
		return "up to date"
	case len(parts) == 0:
		return "no update sources"
	case parts[0] == f.brewTrustPart():
		return f.brewTrustShort()
	case strings.HasPrefix(parts[0], "could not check"):
		return "could not check"
	default:
		return parts[0]
	}
}
