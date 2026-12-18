package mcpserver

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// eventOut is an event as the tools show it: no centroid, short lists.
type eventOut struct {
	ID        int64         `json:"id"`
	Title     string        `json:"title"`
	Topic     string        `json:"topic"`
	Score     float64       `json:"score"`
	Articles  int           `json:"articles"`
	Sources   int           `json:"sources"`
	Countries []string      `json:"countries" jsonschema:"countries of the outlets that cover it (ISO alpha-2)"`
	Langs     []string      `json:"langs"`
	Places    []string      `json:"places,omitempty" jsonschema:"countries the story is about, most cited first"`
	FirstSeen string        `json:"first_seen"`
	LastSeen  string        `json:"last_seen"`
	Velocity  float64       `json:"velocity" jsonschema:"articles per hour over the last hour"`
	Rising    bool          `json:"rising"`
	Headlines []articleOut  `json:"headlines,omitempty" jsonschema:"a few headlines, from different countries when possible"`
	More      *moreCounters `json:"more,omitempty"`
}

// moreCounters say how much a list left out.
type moreCounters struct {
	Countries int `json:"countries,omitempty"`
	Places    int `json:"places,omitempty"`
}

// articleOut is an article as the tools show it.
type articleOut struct {
	ID        int64  `json:"id,omitempty"`
	Title     string `json:"title"`
	Summary   string `json:"summary,omitempty"`
	Outlet    string `json:"outlet"`
	Country   string `json:"country,omitempty"`
	Lang      string `json:"lang,omitempty"`
	URL       string `json:"url"`
	Published string `json:"published"`
	EventID   int64  `json:"event_id,omitempty"`
}

const (
	maxCountries = 20
	maxPlaces    = 8
)

func eventOf(e model.Event) eventOut {
	out := eventOut{
		ID: e.ID, Title: e.Title, Topic: e.Topic, Score: round(e.Score), Articles: e.Articles, Sources: e.Sources,
		Countries: nonNil(e.Countries), Langs: nonNil(e.Langs), Places: e.Places,
		FirstSeen: stamp(e.FirstSeen), LastSeen: stamp(e.LastSeen), Velocity: round(e.Velocity), Rising: e.Rising,
	}
	var more moreCounters
	if n := len(out.Countries); n > maxCountries {
		out.Countries, more.Countries = out.Countries[:maxCountries], n-maxCountries
	}
	if n := len(out.Places); n > maxPlaces {
		out.Places, more.Places = out.Places[:maxPlaces], n-maxPlaces
	}
	if more != (moreCounters{}) {
		out.More = &more
	}
	return out
}

// articleOf shows an article; summary up to that many characters (0: none).
func articleOf(a model.Article, summary int) articleOut {
	out := articleOut{ID: a.ID, Title: a.Title, Outlet: a.Source, Country: a.Country, Lang: a.Lang, URL: a.URL, Published: stamp(a.Published), EventID: a.EventID}
	if summary > 0 {
		out.Summary = clip(a.Summary, summary)
	}
	return out
}

// sample picks up to n headlines telling the story: newest first, from as many
// outlet countries, then outlets, as possible.
func sample(arts []model.Article, n int) []articleOut {
	byNew := slices.Clone(arts)
	slices.SortStableFunc(byNew, func(a, b model.Article) int { return b.Published.Compare(a.Published) })
	var picked []model.Article
	countries, outlets := map[string]bool{}, map[string]bool{}
	pick := func(ok func(model.Article) bool) {
		for _, a := range byNew {
			if len(picked) == n {
				return
			}
			if ok(a) && !slices.ContainsFunc(picked, func(p model.Article) bool { return p.URL == a.URL }) {
				picked = append(picked, a)
				countries[a.Country] = true
				outlets[a.Source] = true
			}
		}
	}
	pick(func(a model.Article) bool { return !countries[a.Country] })
	pick(func(a model.Article) bool { return !outlets[a.Source] })
	pick(func(model.Article) bool { return true })
	out := make([]articleOut, len(picked))
	for i, a := range picked {
		a.EventID = 0 // the event is the one shown
		out[i] = articleOf(a, 0)
	}
	return out
}

// countryGroup is the articles of one outlet country.
type countryGroup[T any] struct {
	Country  string `json:"country" jsonschema:"outlet country (ISO alpha-2), ?? when unknown"`
	Articles int    `json:"articles" jsonschema:"articles from this country, shown or not"`
	Outlets  int    `json:"outlets"`
	Items    []T    `json:"items"`
}

// byCountry groups articles by outlet country, the most covering first, each
// group showing at most perCountry articles (one per outlet first), at most
// total in all.
func byCountry[T any](arts []model.Article, perCountry, total int, show func(model.Article) T) (groups []countryGroup[T], shown int) {
	idx := map[string][]model.Article{}
	var keys []string
	for _, a := range arts {
		c := cmp.Or(a.Country, "??")
		if _, ok := idx[c]; !ok {
			keys = append(keys, c)
		}
		idx[c] = append(idx[c], a)
	}
	slices.SortStableFunc(keys, func(a, b string) int {
		if a == "??" {
			return 1 // unknown last
		}
		if b == "??" {
			return -1
		}
		if c := cmp.Compare(len(idx[b]), len(idx[a])); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	for _, c := range keys {
		list := idx[c]
		outlets := map[string]bool{}
		var first, rest []model.Article
		for _, a := range list {
			if outlets[a.Source] {
				rest = append(rest, a)
				continue
			}
			outlets[a.Source] = true
			first = append(first, a)
		}
		g := countryGroup[T]{Country: c, Articles: len(list), Outlets: len(outlets), Items: []T{}}
		for _, a := range append(first, rest...) {
			if len(g.Items) == perCountry || shown == total {
				break
			}
			g.Items = append(g.Items, show(a))
			shown++
		}
		if len(g.Items) > 0 {
			groups = append(groups, g)
		}
	}
	return groups, shown
}

// parseSince reads "6h", "3d", "90m", an RFC 3339 time or a YYYY-MM-DD day;
// empty is def ago.
func parseSince(s string, now time.Time, def time.Duration) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return now.Add(-def), nil
	}
	if d, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.ParseFloat(d, 64); err == nil && n > 0 {
			return now.Add(-time.Duration(n * 24 * float64(time.Hour))), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("since %q: give a duration back from now (6h, 3d) or a time (RFC 3339 or YYYY-MM-DD)", s)
}

func checkTopic(t string) (string, error) {
	t = strings.ToLower(strings.TrimSpace(t))
	if t == "" || slices.Contains(model.Topics, t) {
		return t, nil
	}
	return "", errors.New("unknown topic " + strconv.Quote(t) + ": one of " + strings.Join(model.Topics, ", "))
}

func country(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }

func limit(n, def, max int) int {
	if n <= 0 {
		return def
	}
	return min(n, max)
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func round(f float64) float64 { return math.Round(f*100) / 100 }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// clip cuts s to at most n characters, on a word when it can.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)[:n]
	cut := string(r)
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.") + "…"
}
