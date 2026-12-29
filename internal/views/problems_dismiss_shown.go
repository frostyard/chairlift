package views

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/frostyard/chairlift/internal/problems"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

type problemSection string

const (
	systemProblems problemSection = "system"
	appProblems    problemSection = "apps"
)

func (p *Problems) shownIn(section problemSection, query string) []problems.Item {
	switch section {
	case systemProblems:
		if p.systemOn && p.outcome == problems.SourceOK {
			return pageview.FilterProblems(p.system, query)
		}
	case appProblems:
		if p.appsOn {
			return pageview.FilterProblems(p.apps, query)
		}
	}
	return nil
}

func (p *Problems) dismissShownBlocked() bool {
	return p.batchBusy || len(p.dismissing) != 0 || p.seen == nil
}

// confirmDismissShown captures the counted cards, not just the filter. A new
// load may publish while the confirmation is open: never silently substitute
// its matches, even if the count didn't change.
func (p *Problems) confirmDismissShown(section problemSection, title string, shown []problems.Item) {
	if len(shown) == 0 || p.dismissShownBlocked() {
		return
	}
	question, body := pageview.DismissShownQuestion(len(shown), title)
	for _, it := range shown {
		if it.LocalCrashGroup() {
			body += " A grouped crash includes all the folders listed in its card."
			break
		}
	}
	p.env.Dialogs.Ask(frostui.Confirm{
		Title:       question,
		Body:        body,
		Action:      pageview.DismissShownLabel(len(shown)),
		Destructive: true, // Make Cancel the default.
		OnConfirm: p.then(func() {
			p.focusFilter = true
			p.dismissShown(section, title, shown)
		}),
		OnCancel: p.then(func() { p.focusFilter = true }),
	})
}

func (p *Problems) dismissShown(section problemSection, title string, shown []problems.Item) {
	if p.dismissShownBlocked() {
		return
	}
	current := p.shownIn(section, p.filter.Peek())
	if !slices.EqualFunc(shown, current, problems.Item.SameDismissalTarget) {
		p.env.Toast("The shown problems changed. Review the list and try again.")
		return
	}
	batch := make(map[string]time.Time, len(shown))
	remaining := make(map[string]int, len(shown))
	for _, it := range shown {
		// Cover the occurrence the user saw, not a new crash that happens
		// while the store write is in progress.
		for id, last := range it.DismissalTargets() {
			if at, ok := batch[id]; !ok || last.After(at) {
				batch[id] = last
			}
			remaining[id]++
		}
	}
	// A malformed source can repeat an ID. The store can't distinguish two
	// records with the same ID, so don't proceed if any weren't counted.
	for _, items := range [][]problems.Item{p.system, p.apps} {
		for _, it := range items {
			for id := range it.DismissalTargets() {
				if count, ok := remaining[id]; ok {
					if count == 0 {
						p.env.ToastError(actionmsg.ProblemDismissFailed("the shown problems", errors.New("a problem ID is shared with a row outside this group")))
						return
					}
					remaining[id]--
				}
			}
		}
	}
	decision := actionmsg.ProblemsDismissShown(p.env.DryRun, len(shown), title)
	if decision.Log != "" {
		log.Println(decision.Log)
	}
	if !decision.Persist {
		p.env.Toast(decision.Toast)
		return
	}
	p.batchBusy = true
	seen := p.seen
	Go(p.env, func() error { return seen.DismissMany(batch) }, func(err error) {
		p.batchBusy = false
		if err != nil {
			p.env.ToastError(actionmsg.ProblemDismissFailed("the shown problems", err))
			return
		}
		if decision.Hide {
			for _, it := range shown {
				delete(p.open, it.ID)
			}
			p.hideDismissals(batch)
		}
		p.env.ToastSuccess(decision.Toast)
		p.env.Record("problems", decision.Toast, "")
	})
}
