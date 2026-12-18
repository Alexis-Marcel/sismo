package source

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	tagRe   = regexp.MustCompile(`(?s)<!--.*?-->|<[^>]*>`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// cleanText strips HTML tags, unescapes entities and collapses white space.
func cleanText(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

// summaryLen is the most runes a summary keeps.
const summaryLen = 400

// titleLen is the most runes a title keeps: a headline, not a page of text
// a third party would hand to the assistant reading sismo.
const titleLen = 300

// maxURL is the longest article URL kept; longer ones are dropped.
const maxURL = 2048

// cleanTitle collapses the white space and control characters of a title
// and cuts it to titleLen runes.
func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, s)
	return truncate(strings.TrimSpace(spaceRe.ReplaceAllString(s, " ")), titleLen)
}

// truncate cuts s to at most n runes, at a word boundary, with an ellipsis.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)[:n]
	cut := string(r)
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.-") + "…"
}

// titleSeps are what outlets put between a headline and their name.
var titleSeps = []string{" | ", " - ", " – ", " — ", " :: "}

// stripOutlet drops a trailing " | Outlet" or " - Outlet" from a title when
// it is the name of the outlet of domain dom ("The Korea Times", "Le
// Monde.fr", "Ghanamma.com"), not when it merely mentions it.
func stripOutlet(title, dom string) string {
	label := outletLabel(dom)
	if len(label) < 3 {
		return title
	}
	full := alnum(strings.TrimPrefix(strings.ToLower(dom), "www."))
	for _, sep := range titleSeps {
		i := strings.LastIndex(title, sep)
		if i <= 0 {
			continue
		}
		if namesOutlet(alnum(title[i+len(sep):]), label, full) {
			return strings.TrimSpace(title[:i])
		}
	}
	return title
}

// namesOutlet tells whether s (letters and digits) is the outlet's name:
// its label or domain, give or take a leading article and a trailing TLD.
func namesOutlet(s, label, full string) bool {
	forms := []string{s}
	for _, a := range []string{"the", "le", "la", "les", "el", "die", "der", "il"} {
		if t, ok := strings.CutPrefix(s, a); ok {
			forms = append(forms, t)
		}
	}
	for _, f := range forms {
		if f == label || f == full {
			return true
		}
		for _, tld := range []string{"com", "fr", "net", "org", "couk", "de", "es", "it", "news"} {
			if t, ok := strings.CutSuffix(f, tld); ok && t == label {
				return true
			}
		}
	}
	return false
}

// outletLabel returns the name part of a domain: "kbs" for "world.kbs.co.kr".
func outletLabel(dom string) string {
	parts := strings.Split(strings.TrimPrefix(strings.ToLower(dom), "www."), ".")
	if len(parts) < 2 {
		return alnum(dom)
	}
	parts = parts[:len(parts)-1]
	for len(parts) > 1 {
		switch parts[len(parts)-1] {
		case "co", "com", "org", "net", "gov", "ac", "ne", "or", "go", "edu", "news":
			parts = parts[:len(parts)-1]
			continue
		}
		break
	}
	return alnum(parts[len(parts)-1])
}

// alnum lowercases s and keeps only its letters and digits.
func alnum(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
