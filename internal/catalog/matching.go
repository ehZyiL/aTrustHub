package catalog

import "strings"

// Matches uses the same contract fixtures as Android's presentation filter.
// Every whitespace-separated word may match any supplied summary field.
func Matches(query string, fields ...string) bool {
	text := strings.ToLower(strings.Join(fields, "\n"))
	return matchesWords(strings.Fields(strings.ToLower(strings.TrimSpace(query))), text)
}

func matchesWords(words []string, text string) bool {
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}
