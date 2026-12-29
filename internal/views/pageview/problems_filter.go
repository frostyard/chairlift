package pageview

import (
	"fmt"
	"strings"

	"github.com/frostyard/chairlift/internal/problems"
)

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
