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
// it names the outlet of domain dom.
func stripOutlet(title, dom string) string {
	label := outletLabel(dom)
	if len(label) < 3 {
		return title
	}
	for _, sep := range titleSeps {
		i := strings.LastIndex(title, sep)
		if i <= 0 {
			continue
		}
		suffix := alnum(title[i+len(sep):])
		if len(suffix) >= 3 && (strings.Contains(suffix, label) || strings.Contains(alnum(dom), suffix)) {
			return strings.TrimSpace(title[:i])
		}
	}
	return title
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
