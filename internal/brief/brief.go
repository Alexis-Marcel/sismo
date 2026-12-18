// Package brief makes the briefing of one person: the stories of the world,
// then those that matter to their country (even small worldwide), to its
// neighbours, and to each of their interests. It keeps no profile: the caller
// passes the person's preferences each time. An event shows in one section
// only, the first of world, country, neighbours and interests.
package brief

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/news"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// Params are one person's preferences.
type Params struct {
	Profile   string        // a saved profile's name: it fills what is not given here
	Country   string        // ISO alpha-2, "" for none
	Neighbors bool          // add the neighbouring countries' section
	Interests []string      // free text, any language: "tech", "écologie", "Formula 1"
	Since     time.Duration // default 24h
	Per       int           // events per section, default 5
}

// Section is one part of the briefing.
type Section struct {
	Key      string `json:"key"`  // "world", "country", "neighbors", "interest:<text>"
	Kind     string `json:"kind"` // world, country, neighbors or interest
	Title    string `json:"title"`
	Code     string `json:"code,omitempty"`
	Interest string `json:"interest,omitempty"`
	Events   []Item `json:"events"`
}

// Item is one event of a section and why it is there.
type Item struct {
	model.Event         // without its centroid
	Why          string // "12 FR outlets", "matches: tech"
	LocalSources int    // distinct outlets of the section's countries covering it
}

// Brief is a person's briefing.
type Brief struct {
	Profile   string    `json:"profile,omitempty"`
	Country   string    `json:"country"`
	Neighbors []string  `json:"neighbors"`
	Sections  []Section `json:"sections"`
}

// Similar is the cosine above which an interest and an event's title are
// the same subject (calibrated on a real day with paraphrase-multilingual: below 0.5, one-word interests catch unrelated short titles).
var Similar = 0.5

// localStore is the store's optional per-country query.
type localStore interface {
	EventsByOutletCountry(ctx context.Context, countries []string, since time.Time, limit int) ([]store.LocalEvent, error)
}

// pool is how many top events the interests are looked for in.
const pool = 1000

// profileStore is the store's optional profiles.
type profileStore interface {
	Profile(ctx context.Context, name string) (store.Profile, error)
}

// Resolve fills the params not given (empty, zero) from the named profile;
// Neighbors is on when either asks for it.
func Resolve(ctx context.Context, st model.Store, p Params) (Params, error) {
	if p.Profile == "" {
		return p, nil
	}
	ps, ok := st.(profileStore)
	if !ok {
		return p, fmt.Errorf("profile %q: this store keeps no profiles", p.Profile)
	}
	pr, err := ps.Profile(ctx, p.Profile)
	if err != nil {
		return p, err
	}
	if p.Country == "" {
		p.Country = pr.Country
	}
	p.Neighbors = p.Neighbors || pr.Neighbors
	if len(p.Interests) == 0 {
		p.Interests = pr.Interests
	}
	if p.Since <= 0 {
		p.Since = pr.Since
	}
	if p.Per <= 0 {
		p.Per = pr.Per
	}
	return p, nil
}

// Build makes the briefing, its params first resolved from their profile.
// emb may be nil: interests then match by topic and title words only.
func Build(ctx context.Context, st model.Store, emb model.Embedder, p Params) (Brief, error) {
	p, err := Resolve(ctx, st, p)
	if err != nil {
		return Brief{}, err
	}
	if p.Since <= 0 {
		p.Since = 24 * time.Hour
	}
	if p.Per <= 0 {
		p.Per = 5
	}
	p.Country = strings.ToUpper(strings.TrimSpace(p.Country))
	since := time.Now().Add(-p.Since)
	b := Brief{Profile: p.Profile, Country: p.Country, Neighbors: []string{}}
	seen := map[int64]bool{}
	take := func(items []Item) []Item {
		out := []Item{}
		for _, it := range items {
			if len(out) == p.Per {
				break
			}
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			it.Centroid = nil
			out = append(out, it)
		}
		return out
	}

	top, err := st.Events(ctx, model.EventQuery{Since: since, Limit: pool})
	if err != nil {
		return Brief{}, err
	}
	var world []Item
	for _, e := range top {
		if len(e.Countries) >= 3 || e.Sources >= 5 {
			world = append(world, Item{Event: e, Why: fmt.Sprintf("%d outlets, %d countries", e.Sources, len(e.Countries))})
		}
	}
	b.Sections = append(b.Sections, Section{Key: "world", Kind: "world", Title: "World", Events: take(world)})

	if p.Country != "" {
		items, err := local(ctx, st, []string{p.Country}, since, 4*p.Per+20)
		if err != nil {
			return Brief{}, err
		}
		b.Sections = append(b.Sections, Section{Key: "country", Kind: "country", Code: p.Country, Title: p.Country, Events: take(items)})
		if p.Neighbors {
			b.Neighbors = append(b.Neighbors, Neighbors(p.Country)...)
			if len(b.Neighbors) > 0 {
				items, err := local(ctx, st, b.Neighbors, since, 4*p.Per+20)
				if err != nil {
					return Brief{}, err
				}
				b.Sections = append(b.Sections, Section{Key: "neighbors", Kind: "neighbors", Title: "Neighbours", Events: take(items)})
			}
		}
	}

	for _, in := range p.Interests {
		in = strings.TrimSpace(in)
		if in == "" {
			continue
		}
		items, err := interest(ctx, st, emb, in, top, since)
		if err != nil {
			return Brief{}, err
		}
		b.Sections = append(b.Sections, Section{Key: "interest:" + in, Kind: "interest", Interest: in, Title: in, Events: take(items)})
	}
	return b, nil
}

// local ranks the events that matter to these countries: by the outlets of
// theirs covering them, then by the events about them (places).
func local(ctx context.Context, st model.Store, countries []string, since time.Time, n int) ([]Item, error) {
	label := strings.Join(countries, ",")
	if len(countries) > 3 {
		label = "neighbouring"
	}
	byID := map[int64]*Item{}
	var order []int64
	add := func(e model.Event, local int, about bool) {
		it, ok := byID[e.ID]
		if !ok {
			it = &Item{Event: e}
			byID[e.ID], order = it, append(order, e.ID)
		}
		it.LocalSources = max(it.LocalSources, local)
		switch {
		case it.LocalSources > 0 && about:
			it.Why = fmt.Sprintf("%d %s outlets, about %s", it.LocalSources, label, strings.Join(placesIn(e, countries), ","))
		case it.LocalSources > 0:
			it.Why = fmt.Sprintf("%d %s outlets", it.LocalSources, label)
		case about:
			it.Why = "about " + strings.Join(placesIn(e, countries), ",")
		}
	}
	if ls, ok := st.(localStore); ok {
		evs, err := ls.EventsByOutletCountry(ctx, countries, since, n)
		if err != nil {
			return nil, err
		}
		for _, e := range evs {
			add(e.Event, e.Local, len(placesIn(e.Event, countries)) > 0)
		}
	} else {
		for _, c := range countries {
			evs, err := st.Events(ctx, model.EventQuery{Since: since, Country: c, Limit: n})
			if err != nil {
				return nil, err
			}
			for _, e := range evs {
				add(e, 1, len(placesIn(e, countries)) > 0)
			}
		}
	}
	for _, c := range countries {
		evs, err := st.Events(ctx, model.EventQuery{Since: since, Place: c, Limit: n})
		if err != nil {
			return nil, err
		}
		for _, e := range evs {
			add(e, 0, true)
		}
	}
	items := make([]Item, 0, len(order))
	for _, id := range order {
		items = append(items, *byID[id])
	}
	// National importance: local outlets count most, being about the
	// country counts as two of them, the world's score breaks ties.
	rank := func(it Item) int {
		r := it.LocalSources
		if len(placesIn(it.Event, countries)) > 0 {
			r += 2
		}
		return r
	}
	slices.SortStableFunc(items, func(a, b Item) int {
		if c := cmp.Compare(rank(b), rank(a)); c != 0 {
			return c
		}
		return cmp.Compare(b.Score, a.Score)
	})
	return items, nil
}

func placesIn(e model.Event, countries []string) []string {
	var out []string
	for _, p := range e.Places {
		if slices.Contains(countries, p) {
			out = append(out, p)
		}
	}
	return out
}

// topicNames maps the names people give a topic, in English and French, to
// model.Topics.
var topicNames = map[string]string{
	"geopolitics": "geopolitics", "geopolitique": "geopolitics",
	"politics": "politics", "politique": "politics",
	"economy": "economy", "economie": "economy", "business": "economy",
	"tech": "tech", "technology": "tech", "technologie": "tech",
	"ai": "ai", "ia": "ai", "artificial intelligence": "ai", "intelligence artificielle": "ai",
	"science": "science", "sciences": "science",
	"climate": "climate", "climat": "climate", "ecologie": "climate", "ecology": "climate", "environment": "climate", "environnement": "climate",
	"health": "health", "sante": "health",
	"culture": "culture",
	"sport":   "sport", "sports": "sport",
}

// TopicOf is the topic an interest names, "" when it names none.
func TopicOf(interest string) string {
	return topicNames[news.CopyKey(interest)]
}

// interest ranks the events of one interest: its topic when it names one,
// else the titles closest in meaning to it, else the titles holding its words.
func interest(ctx context.Context, st model.Store, emb model.Embedder, in string, top []model.Event, since time.Time) ([]Item, error) {
	if t := TopicOf(in); t != "" {
		evs, err := st.Events(ctx, model.EventQuery{Since: since, Topic: t, Limit: 50})
		if err != nil {
			return nil, err
		}
		items := make([]Item, len(evs))
		for i, e := range evs {
			items[i] = Item{Event: e, Why: "topic: " + t}
		}
		return items, nil
	}
	type scored struct {
		Item
		sim float64
	}
	var hits []scored
	words := news.Words(news.Fold(in))
	for _, e := range top {
		if hasWords(e.Title, words) {
			hits = append(hits, scored{Item{Event: e, Why: "matches: " + in}, 2})
		}
	}
	if emb != nil && !strings.HasPrefix(emb.Name(), "hash") {
		sims, err := similarities(ctx, emb, in, top)
		if err != nil {
			return nil, err
		}
		for i, e := range top {
			if sims[i] >= Similar && len(news.Words(e.Title)) >= 4 && !hasWords(e.Title, words) {
				hits = append(hits, scored{Item{Event: e, Why: fmt.Sprintf("close to: %s (%.2f)", in, sims[i])}, sims[i]})
			}
		}
	}
	// The closest in meaning first; among equals, the most covered.
	slices.SortStableFunc(hits, func(a, b scored) int {
		if c := cmp.Compare(b.sim, a.sim); c != 0 {
			return c
		}
		return cmp.Compare(b.Score, a.Score)
	})
	items := make([]Item, len(hits))
	for i, h := range hits {
		items[i] = h.Item
	}
	return items, nil
}

// hasWords tells whether every word appears as a whole word of the title.
func hasWords(title string, words []string) bool {
	if len(words) == 0 {
		return false
	}
	tw := news.Words(news.Fold(title))
	for _, w := range words {
		if !slices.Contains(tw, w) {
			return false
		}
	}
	return true
}

// The titles' vectors, kept a while: a briefing asks for the same few
// hundred titles again and again.
var (
	cacheMu sync.Mutex
	cache   = map[string]cached{}
)

type cached struct {
	vec []float32
	at  time.Time
}

const cacheFor = 15 * time.Minute

// similarities are the cosines of the interest with each event's title.
func similarities(ctx context.Context, emb model.Embedder, in string, evs []model.Event) ([]float64, error) {
	now := time.Now()
	key := func(s string) string { return emb.Name() + "\x00" + s }
	texts := []string{in}
	for _, e := range evs {
		texts = append(texts, e.Title)
	}
	vecs := make([][]float32, len(texts))
	var missing []int
	cacheMu.Lock()
	for k, c := range cache {
		if now.Sub(c.at) > cacheFor {
			delete(cache, k)
		}
	}
	for i, t := range texts {
		if c, ok := cache[key(t)]; ok {
			vecs[i] = c.vec
		} else {
			missing = append(missing, i)
		}
	}
	cacheMu.Unlock()
	if len(missing) > 0 {
		ask := make([]string, len(missing))
		for j, i := range missing {
			ask[j] = texts[i]
		}
		got, err := emb.Embed(ctx, ask)
		if err != nil {
			return nil, fmt.Errorf("embed interest: %w", err)
		}
		if len(got) != len(ask) {
			return nil, fmt.Errorf("embed interest: %d vectors for %d texts", len(got), len(ask))
		}
		cacheMu.Lock()
		for j, i := range missing {
			vecs[i] = got[j]
			cache[key(texts[i])] = cached{got[j], now}
		}
		cacheMu.Unlock()
	}
	out := make([]float64, len(evs))
	for i := range evs {
		out[i] = embed.Cosine(vecs[0], vecs[i+1])
	}
	return out, nil
}
