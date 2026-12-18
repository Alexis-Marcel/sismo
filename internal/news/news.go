// Package news holds what more than one part of sismo needs to read articles
// as a reader does: a text's words, folded without case and accents; the key
// the copies of one syndicated headline share; an event's articles grouped by
// outlet country; and the durations people write ("3d", "6h").
package news

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Words splits a text into its words: runs of letters and digits.
func Words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Fold lowercases s and drops the accents of Latin letters, as the store's
// full-text index does.
func Fold(s string) string {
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

// CopyKey is a headline reduced to its folded words: the copies of one
// syndicated article, on different outlets, share it.
func CopyKey(title string) string { return Fold(strings.Join(Words(title), " ")) }

// Unknown is the country of articles whose outlet country is not known.
const Unknown = ""

// Group is the articles of an event from the outlets of one country.
type Group struct {
	Country  string          // ISO alpha-2, Unknown last
	Articles []model.Article // in the order given
	Outlets  int             // distinct outlets
}

// ByCountry groups articles by outlet country, the country with the most
// articles first (ties by code), unknown last.
func ByCountry(arts []model.Article) []Group {
	idx := map[string]int{}
	var groups []Group
	for _, a := range arts {
		i, ok := idx[a.Country]
		if !ok {
			i = len(groups)
			idx[a.Country] = i
			groups = append(groups, Group{Country: a.Country})
		}
		groups[i].Articles = append(groups[i].Articles, a)
	}
	for i := range groups {
		groups[i].Outlets = outlets(groups[i].Articles)
	}
	slices.SortFunc(groups, func(a, b Group) int {
		if (a.Country == Unknown) != (b.Country == Unknown) {
			if a.Country == Unknown {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(len(b.Articles), len(a.Articles)), strings.Compare(a.Country, b.Country))
	})
	return groups
}

func outlets(arts []model.Article) int {
	seen := map[string]bool{}
	for _, a := range arts {
		seen[a.Source] = true
	}
	return len(seen)
}

// OutletsFirst orders articles so that one article of each outlet comes
// before the second of any, keeping the given order otherwise.
func OutletsFirst(arts []model.Article) []model.Article {
	seen := map[string]bool{}
	first := make([]model.Article, 0, len(arts))
	var rest []model.Article
	for _, a := range arts {
		if seen[a.Source] {
			rest = append(rest, a)
			continue
		}
		seen[a.Source] = true
		first = append(first, a)
	}
	return append(first, rest...)
}

// Uniq keeps the first article of each headline (by CopyKey) and counts the
// copies of each, the kept one included.
func Uniq(arts []model.Article) (uniq []model.Article, copies map[string]int) {
	copies = map[string]int{}
	for _, a := range arts {
		k := CopyKey(a.Title)
		if copies[k]++; copies[k] == 1 {
			uniq = append(uniq, a)
		}
	}
	return uniq, copies
}

// ParseDuration reads a positive number of days ("3d", "1.5d") or a positive
// Go duration ("6h", "90m").
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if d, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.ParseFloat(d, 64); err == nil && n > 0 {
			return time.Duration(n * 24 * float64(time.Hour)), nil
		}
	} else if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d, nil
	}
	return 0, fmt.Errorf("%q: give days (3d) or a duration (6h)", s)
}
