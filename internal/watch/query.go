package watch

import (
	"strings"
	"unicode"

	"github.com/Alexis-Marcel/sismo/internal/news"
)

// Query is a watch's query: groups of words separated by commas, a group
// matching a text that holds all its words as whole words, the query matching
// when one group does. "crypto, MiCA, Ledger hack" is crypto OR MiCA OR
// (Ledger AND hack); a standalone OR in capitals separates groups too. A word in capitals (an acronym such as AI or EU) only
// matches in capitals; the others match whatever their case and accents.
type Query struct {
	groups []group
}

type group struct {
	text         string // its words, for a full-text search
	exact, loose []string
}

// ParseQuery reads a query; ok is false when it has no word.
func ParseQuery(s string) (q Query, ok bool) {
	var g group
	var raw []string
	end := func() {
		if len(raw) > 0 {
			g.text = strings.Join(raw, " ")
			q.groups = append(q.groups, g)
		}
		g, raw = group{}, nil
	}
	for part := range strings.SplitSeq(s, ",") {
		for _, w := range news.Words(part) {
			switch {
			case w == "OR":
				end()
			case isAcronym(w):
				raw = append(raw, w)
				g.exact = append(g.exact, w)
			default:
				raw = append(raw, w)
				g.loose = append(g.loose, news.Fold(w))
			}
		}
		end()
	}
	return q, len(q.groups) > 0
}

// Match tells whether one group of the query is wholly in the text.
func (q Query) Match(text string) bool {
	if len(q.groups) == 0 {
		return false
	}
	ws := news.Words(text)
	exact, loose := make(map[string]bool, len(ws)), make(map[string]bool, len(ws))
	for _, w := range ws {
		exact[w] = true
		loose[news.Fold(w)] = true
	}
	for _, g := range q.groups {
		if all(g.exact, exact) && all(g.loose, loose) {
			return true
		}
	}
	return false
}

func all(ws []string, in map[string]bool) bool {
	for _, w := range ws {
		if !in[w] {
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
