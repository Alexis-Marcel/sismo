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

// eventOut is an event in full (detail): no centroid, short lists.
type eventOut struct {
	ID        int64         `json:"id"`
	Title     string        `json:"title"`
	Topic     string        `json:"topic"`
	Score     float64       `json:"score"`
	Articles  int           `json:"articles"`
	Sources   int           `json:"sources"`
	Countries []string      `json:"countries"`
	Langs     []string      `json:"langs"`
	Places    []string      `json:"places,omitempty"`
	FirstSeen string        `json:"first_seen"`
	LastSeen  string        `json:"last_seen"`
	Velocity  float64       `json:"velocity"`
	Rising    bool          `json:"rising"`
	Growth    float64       `json:"growth"`
	Headlines []articleOut  `json:"headlines,omitempty"`
	More      *moreCounters `json:"more,omitempty"`
}

// eventBrief is an event in a list: its counts, where it is covered most and
// one headline. It is the default shape of world_events and the resources.
type eventBrief struct {
	ID           int64        `json:"id"`
	Title        string       `json:"title"`
	Topic        string       `json:"topic"`
	Score        float64      `json:"score"`
	Articles     int          `json:"articles"`
	Sources      int          `json:"sources"`
	Countries    int          `json:"countries"`
	TopCountries []string     `json:"top_countries"`
	Rising       bool         `json:"rising"`
	Growth       float64      `json:"growth"`
	FirstSeen    string       `json:"first_seen"`
	LastSeen     string       `json:"last_seen"`
	Headline     *headlineOut `json:"headline,omitempty"`
}

// headlineOut is one headline of a story.
type headlineOut struct {
	Title     string `json:"title"`
	Outlet    string `json:"outlet"`
	Country   string `json:"country,omitempty"`
	URL       string `json:"url"`
	Published string `json:"published"`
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
	Copies    int    `json:"copies,omitempty"` // same headline in this country, this one included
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

// topCountries are the n outlet countries with the most articles (ties by
// code); the event's own list when there are no articles.
func topCountries(e model.Event, arts []model.Article, n int) []string {
	count := map[string]int{}
	for _, a := range arts {
		if a.Country != "" {
			count[a.Country]++
		}
	}
	keys := make([]string, 0, len(count))
	for c := range count {
		keys = append(keys, c)
	}
	if len(keys) == 0 {
		keys = slices.Clone(e.Countries)
	}
	slices.SortStableFunc(keys, func(a, b string) int {
		if c := cmp.Compare(count[b], count[a]); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	return nonNil(keys[:min(n, len(keys))])
}

// briefOf shows an event in a list, its articles giving the top countries,
// the growth and the headline.
func briefOf(e model.Event, arts []model.Article, now time.Time) eventBrief {
	b := eventBrief{
		ID: e.ID, Title: e.Title, Topic: e.Topic, Score: round(e.Score), Articles: e.Articles, Sources: e.Sources,
		Countries: len(e.Countries), TopCountries: topCountries(e, arts, 5), Rising: e.Rising, Growth: growth(arts, now),
		FirstSeen: stamp(e.FirstSeen), LastSeen: stamp(e.LastSeen),
	}
	if h, ok := headline(e, arts); ok {
		b.Headline = &headlineOut{Title: h.Title, Outlet: h.Source, Country: h.Country, URL: h.URL, Published: stamp(h.Published)}
	}
	return b
}

// headline picks the newest article whose headline says more than the
// event's title, else the newest.
func headline(e model.Event, arts []model.Article) (model.Article, bool) {
	if len(arts) == 0 {
		return model.Article{}, false
	}
	title := normTitle(e.Title)
	var best, other model.Article
	for _, a := range arts {
		if a.Published.After(best.Published) || best.URL == "" {
			best = a
		}
		if normTitle(a.Title) != title && (a.Published.After(other.Published) || other.URL == "") {
			other = a
		}
	}
	if other.URL != "" {
		return other, true
	}
	return best, true
}

// growth compares the pace of distinct outlets covering the story in the last
// 2 hours with the 6 hours before: 1 is steady, above 1 it accelerates, 0
// means no outlet in the last 2 hours. With nothing before, the base is one
// outlet.
func growth(arts []model.Article, now time.Time) float64 {
	recent, before := map[string]bool{}, map[string]bool{}
	for _, a := range arts {
		t := a.Published
		if t.IsZero() || t.After(now) {
			t = a.Fetched
		}
		switch age := now.Sub(t); {
		case age < 0:
		case age < 2*time.Hour:
			recent[a.Source] = true
		case age < 8*time.Hour:
			before[a.Source] = true
		}
	}
	if len(recent) == 0 {
		return 0
	}
	return round(float64(len(recent)) / 2 / (float64(max(len(before), 1)) / 6))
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

// byCountry groups articles by outlet country, the most covering first. In
// each group the copies of one headline (syndicated articles) show once, with
// their count; each group shows at most perCountry headlines (one per outlet
// first), at most total in all.
func byCountry[T any](arts []model.Article, perCountry, total int, show func(a model.Article, copies int) T) (groups []countryGroup[T], shown int) {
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
		copies := map[string]int{}
		outlets := map[string]bool{}
		var uniq []model.Article
		for _, a := range list {
			outlets[a.Source] = true
			t := normTitle(a.Title)
			if copies[t]++; copies[t] == 1 {
				uniq = append(uniq, a)
			}
		}
		seen := map[string]bool{}
		var first, rest []model.Article
		for _, a := range uniq {
			if seen[a.Source] {
				rest = append(rest, a)
				continue
			}
			seen[a.Source] = true
			first = append(first, a)
		}
		g := countryGroup[T]{Country: c, Articles: len(list), Outlets: len(outlets), Items: []T{}}
		for _, a := range append(first, rest...) {
			if len(g.Items) == perCountry || shown == total {
				break
			}
			n := copies[normTitle(a.Title)]
			if n < 2 {
				n = 0
			}
			g.Items = append(g.Items, show(a, n))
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
