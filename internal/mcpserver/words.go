package mcpserver

import (
	"strings"
	"unicode"
)

// words splits a text into its words: runs of letters and digits.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// normTitle is a headline reduced to its words, lowercase and without
// accents: the copies of a syndicated article share it.
func normTitle(t string) string { return fold(strings.Join(words(t), " ")) }

// fold lowercases s and drops the accents of Latin letters, as the store's
// full-text index does.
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

// matcher tells whether a text holds every word of a query as a whole word.
// A word written in capitals (an acronym such as AI or EU) only matches in
// capitals, so that "AI" does not find the Italian "ai"; the others match
// whatever their case and accents.
type matcher struct {
	exact, loose []string
}

func newMatcher(query string) matcher {
	var m matcher
	for _, w := range words(query) {
		if isAcronym(w) {
			m.exact = append(m.exact, w)
		} else {
			m.loose = append(m.loose, fold(w))
		}
	}
	return m
}

func (m matcher) match(text string) bool {
	ws := words(text)
	exact, loose := make(map[string]bool, len(ws)), make(map[string]bool, len(ws))
	for _, w := range ws {
		exact[w] = true
		loose[fold(w)] = true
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
