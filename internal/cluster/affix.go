package cluster

import (
	"strings"
	"unicode"
)

// Outlets frame their headlines with their own name or a section: "… - Новини
// Івано-Франківська", "…_新闻频道_中华网", "Polizei-News Rhein-Neckar-Kreis: …".
// Embedded with the headline, that frame makes every article of the outlet
// look alike (0.93 for two unrelated stories of one outlet, 0.50 without it),
// so whole outlets glued into one event. affixes learns, per outlet, the
// heads and tails of its titles it repeats, and strips them before embedding.

// separators split a title into segments. A colon only ends a head: it opens
// a lead-in, never an outlet's name.
var separators = []string{" - ", " – ", " — ", " | ", "｜", " · ", "_", " :: ", ": "}

// maxAffixes bounds the remembered heads and tails; past it the memory starts
// over.
const maxAffixes = 200000

// affixes counts, per outlet, the heads and tails of its titles.
type affixes struct {
	n map[string]int
}

// cut is a place a title may be split: title[:at] is the head, title[next:]
// the tail.
type cut struct{ at, next int }

func cuts(title string) []cut {
	var out []cut
	for _, sep := range separators {
		for i := 0; ; {
			j := strings.Index(title[i:], sep)
			if j < 0 {
				break
			}
			at := i + j
			out = append(out, cut{at, at + len(sep)})
			if sep == ": " {
				out[len(out)-1].next = -at - len(sep) // head only
			}
			i = at + len(sep)
		}
	}
	return out
}

func headKey(source, head string) string { return source + "\x00<" + norm(head) }
func tailKey(source, tail string) string { return source + "\x00>" + norm(tail) }
func norm(s string) string               { return strings.ToLower(strings.TrimSpace(s)) }

// observe records the heads and tails of a title.
func (x *affixes) observe(source, title string) {
	if x.n == nil || len(x.n) > maxAffixes {
		x.n = map[string]int{}
	}
	for _, c := range cuts(title) {
		if c.at > 0 {
			x.n[headKey(source, title[:c.at])]++
		}
		if c.next > 0 && c.next < len(title) {
			x.n[tailKey(source, title[c.next:])]++
		}
	}
}

// unobserve takes back what observe counted for a title, when its batch
// failed and will come again (an embedder outage must not inflate the counts).
func (x *affixes) unobserve(source, title string) {
	for _, c := range cuts(title) {
		if c.at > 0 {
			x.dec(headKey(source, title[:c.at]))
		}
		if c.next > 0 && c.next < len(title) {
			x.dec(tailKey(source, title[c.next:]))
		}
	}
}

func (x *affixes) dec(k string) {
	if x.n[k] > 1 {
		x.n[k]--
	} else {
		delete(x.n, k)
	}
}

// strip removes the longest head and tail the outlet repeats (seen at least
// twice) or that name the outlet, keeping a non-empty middle.
func (x *affixes) strip(source, title string) string {
	start, end := 0, len(title)
	for _, c := range cuts(title) {
		if c.next > 0 && c.at < end && c.next < len(title) {
			if t := title[c.next:]; x.n[tailKey(source, t)] >= 2 || namesOutlet(source, t) {
				end = c.at
			}
		}
	}
	for _, c := range cuts(title) {
		next := c.next
		if next < 0 {
			next = -next
		}
		if c.at > 0 && next > start && next < end {
			if h := title[:c.at]; x.n[headKey(source, h)] >= 2 || namesOutlet(source, h) {
				start = next
			}
		}
	}
	if t := strings.TrimSpace(title[start:end]); t != "" {
		return t
	}
	return strings.TrimSpace(title)
}

// namesOutlet reports whether a segment is the outlet's name: its letters
// contain the domain's main label ("Sanremonews.it" for sanremonews.it).
// Names that do not spell the domain ("Kölner Stadt-Anzeiger" for ksta.de)
// are learnt by repetition instead.
func namesOutlet(source, seg string) bool {
	label := source
	if i := strings.LastIndex(label, "."); i > 0 {
		label = label[:i]
	}
	if i := strings.LastIndex(label, "."); i >= 0 {
		label = label[i+1:]
	}
	if len(label) < 4 {
		return letters(seg) == letters(source)
	}
	return strings.Contains(letters(seg), letters(label)) && len([]rune(seg)) <= 3*len(label)
}

func letters(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
