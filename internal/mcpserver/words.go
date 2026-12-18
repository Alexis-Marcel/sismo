package mcpserver

import (
	"unicode"

	"github.com/Alexis-Marcel/sismo/internal/news"
)

// matcher tells whether a text holds every word of a query as a whole word.
// A word written in capitals (an acronym such as AI or EU) only matches in
// capitals, so that "AI" does not find the Italian "ai"; the others match
// whatever their case and accents.
type matcher struct {
	exact, loose []string
}

func newMatcher(query string) matcher {
	var m matcher
	for _, w := range news.Words(query) {
		if isAcronym(w) {
			m.exact = append(m.exact, w)
		} else {
			m.loose = append(m.loose, news.Fold(w))
		}
	}
	return m
}

func (m matcher) match(text string) bool {
	ws := news.Words(text)
	exact, loose := make(map[string]bool, len(ws)), make(map[string]bool, len(ws))
	for _, w := range ws {
		exact[w] = true
		loose[news.Fold(w)] = true
	}
	for _, w := range m.exact {
		if !exact[w] {
			return false
		}
	}
	for _, w := range m.loose {
		if !loose[w] {
			return false
		}
	}
	return true
}

// isAcronym: at least two letters, all in capitals.
func isAcronym(w string) bool {
	letters := 0
	for _, r := range w {
		if unicode.IsLetter(r) {
			if !unicode.IsUpper(r) {
				return false
			}
			letters++
		}
	}
	return letters >= 2
}
