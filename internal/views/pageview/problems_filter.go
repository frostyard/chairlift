package pageview

import (
	"fmt"
	"strings"

	"github.com/frostyard/chairlift/internal/problems"
)

// FilterRoutineDiskUnlocks leaves out the normal Secure Boot record of a
// disk that unlocked after a retry: PCR_CHANGED with fewer than 10 retries.
// It is presentation-only: the input records and report sending stay
// unchanged.
func FilterRoutineDiskUnlocks(items []problems.Item) []problems.Item {
	filtered := make([]problems.Item, 0, len(items))
	for _, it := range items {
		if !routineDiskUnlock(it) {
			filtered = append(filtered, it)
		}
	}
	return filtered
}

func routineDiskUnlock(it problems.Item) bool {
	if !it.KnownKind || it.Kind != problems.KindTPMUnlock {
		return false
	}
	if it.ValidString("outcome") != "ok_after_retry" || it.ValidString("tpm_rc") != "PCR_CHANGED" {
		return false
	}
	retries, ok := it.Field("retries")
	if !ok || !retries.Valid {
		return false
	}
	n, ok := retries.Value.(int)
	return ok && n >= 0 && n < 10
}

// FilterProblems matches every word of query, case-insensitively, against
// the card's title, kind and details. It does not change reporting or the
// inventory of undismissed problems.
func FilterProblems(items []problems.Item, query string) []problems.Item {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return items
	}
	var matches []problems.Item
	for _, it := range items {
		var text strings.Builder
		text.WriteString(problems.Title(it))
		text.WriteString("\n" + it.Kind + "\n" + strings.ReplaceAll(it.Kind, "_", " "))
		for _, row := range ProblemDetails(it) {
			text.WriteString("\n")
			text.WriteString(row.Subtitle)
		}
		haystack := strings.ToLower(text.String())
		if containsWords(haystack, words) {
			matches = append(matches, it)
		}
	}
	return matches
}

func containsWords(text string, words []string) bool {
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

// ProblemsNoMatch is the empty state of a filtered list with no matches.
func ProblemsNoMatch() Row {
	return Row{Title: "No problems match", Subtitle: "Try another name, kind, or text."}
}

// DismissShownLabel counts the cards that the section action can dismiss.
func DismissShownLabel(count int) string { return fmt.Sprintf("Dismiss %d shown", count) }

// DismissShownQuestion identifies both the count and the section to confirm.
func DismissShownQuestion(count int, section string) (title, body string) {
	problems := fmt.Sprintf("%d problems", count)
	if count == 1 {
		problems = "1 problem"
	}
	return fmt.Sprintf("Dismiss %s in %s?", problems, section),
		"Only the problems shown in this section will be hidden. They'll show again if they happen again."
}
