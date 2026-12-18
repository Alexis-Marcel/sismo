package watch

import (
	"strings"
	"unicode"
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
		for _, w := range words(part) {
			switch {
			case w == "OR":
				end()
			case isAcronym(w):
				raw = append(raw, w)
				g.exact = append(g.exact, w)
			default:
				raw = append(raw, w)
				g.loose = append(g.loose, fold(w))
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
	ws := words(text)
	exact, loose := make(map[string]bool, len(ws)), make(map[string]bool, len(ws))
	for _, w := range ws {
		exact[w] = true
		loose[fold(w)] = true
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

// words splits a text into its words: runs of letters and digits.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// fold lowercases s and drops the accents of Latin letters, as the store's
// full-text index and world_search do.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		if b, ok := folds[r]; ok {
			return b
		}
		return r
	}, s)
}

var folds = func() map[rune]rune {
	m := map[rune]rune{}
	for _, set := range []string{"aàáâãäåāăą", "cçćčĉ", "dď", "eèéêëēėęěĕ", "gğĝ", "iìíîïīįı", "lłľ", "nñńň",
		"oòóôõöøōő", "rř", "sśšşŝ", "tťţ", "uùúûüūůűų", "yýÿ", "zźżž"} {
		r := []rune(set)
		for _, x := range r[1:] {
			m[x] = r[0]
		}
	}
	return m
}()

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
