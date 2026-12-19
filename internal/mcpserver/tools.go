package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/Alexis-Marcel/sismo/internal/wake"
)

// --- Inputs and outputs ---

type eventsIn struct {
	Since   string `json:"since,omitempty" jsonschema:"seen since: 6h, 3d, RFC 3339 or YYYY-MM-DD; default 24h"`
	Topic   string `json:"topic,omitempty" jsonschema:"geopolitics, politics, economy, tech, ai, science, climate, health, culture, sport or other"`
	Country string `json:"country,omitempty" jsonschema:"covered by outlets of this country (ISO alpha-2)"`
	Place   string `json:"place,omitempty" jsonschema:"about this country (ISO alpha-2)"`
	Rising  bool   `json:"rising,omitempty" jsonschema:"only stories growing fast now"`
	Limit   int    `json:"limit,omitempty" jsonschema:"default 20, at most 50"`
	Detail  bool   `json:"detail,omitempty" jsonschema:"full shape: all countries, languages, places, velocity, 3 headlines"`
}
type eventsOut struct {
	Since  string `json:"since"`
	Events any    `json:"events"`         // []eventBrief, or []eventOut with detail
	Note   string `json:"note,omitempty"` // why there may be none
}

// noModel is said when sismo runs without an embedding model.
const noModel = "no embedding model: stories are not grouped; articles are stored, use world_search"

type idIn struct {
	ID int64 `json:"id" jsonschema:"event id"`
}
type eventDetailOut struct {
	Event     eventOut                   `json:"event"`
	Countries []countryGroup[articleOut] `json:"by_country"`
	Shown     int                        `json:"shown"`
	Total     int                        `json:"total"`
}

type compareItem struct {
	Title     string `json:"title"`
	Summary   string `json:"summary,omitempty"`
	Outlet    string `json:"outlet"`
	Lang      string `json:"lang,omitempty"`
	URL       string `json:"url"`
	Published string `json:"published"`
	Copies    int    `json:"copies,omitempty"`
}
type compareOut struct {
	Event     eventOut                    `json:"event"`
	Countries []countryGroup[compareItem] `json:"by_country"`
}

type searchIn struct {
	Query      string `json:"query" jsonschema:"words that must all appear as whole words; capitals (AI, EU) match only capitals"`
	Since      string `json:"since,omitempty" jsonschema:"published since: 6h, 3d or a time; default 7d"`
	Limit      int    `json:"limit,omitempty" jsonschema:"default 20, at most 100"`
	MinSources int    `json:"min_sources,omitempty" jsonschema:"only articles of stories covered by at least this many outlets"`
}
type searchOut struct {
	Articles []articleOut `json:"articles"`
	Events   []eventBrief `json:"events"`
}

type sourceOut struct {
	Name      string `json:"name"`
	Every     string `json:"every"`
	LastFetch string `json:"last_fetch,omitempty"`
	LastOK    string `json:"last_ok,omitempty"`
	LastError string `json:"last_error,omitempty"`
	Failures  int    `json:"failures,omitempty"`
	Fetches   int    `json:"fetches"`
	Fetched   int    `json:"fetched"`
	New       int    `json:"new"`
	Changed   int    `json:"events_changed"`
	Risen     int    `json:"events_risen"`
}
type statusOut struct {
	Now       string      `json:"now"`
	Sources   []sourceOut `json:"sources"`
	Fetched   int         `json:"fetched"`
	New       int         `json:"new"`
	Changed   int         `json:"events_changed"`
	Risen     int         `json:"events_risen"`
	LastPrune string      `json:"last_prune,omitempty"`
	Today     int         `json:"events_24h"`
	Backlog   int         `json:"backlog,omitempty"` // the queue: articles waiting to be grouped
	Skipped   int         `json:"skipped,omitempty"` // in no event, too old to be grouped
	DrainRate float64     `json:"drain_per_min,omitempty"`
	Embedder  string      `json:"embedder,omitempty"` // none, up, unavailable or failing
	Cluster   string      `json:"cluster_error,omitempty"`
	HeapMB    float64     `json:"heap_mb,omitempty"`
	Wake      *wake.Last  `json:"last_wake,omitempty"`
	Note      string      `json:"note,omitempty"`
}

// --- Tools ---

func (s *Server) addTools() {
	tool(s, "world_events", "The world's top stories",
		"What is happening in the world: the most important stories seen since a time, highest score first. "+
			"A story groups the articles telling it in any language; its score grows with distinct outlets, countries and speed. "+
			"Each gives id, title, topic, score, counts, top 5 outlet countries, rising, growth (pace of new outlets in the last 2h "+
			"vs the 6h before: 1 steady, >1 accelerating) and one headline. detail: true adds all countries, languages, places, "+
			"velocity and 3 headlines. Start a briefing here, then world_event or world_compare on an id.",
		func(ctx context.Context, in eventsIn) (eventsOut, error) {
			since, err := parseSince(in.Since, s.now(), 24*time.Hour)
			if err != nil {
				return eventsOut{}, err
			}
			topic, err := checkTopic(in.Topic)
			if err != nil {
				return eventsOut{}, err
			}
			q := model.EventQuery{Since: since, Topic: topic, Country: country(in.Country), Place: country(in.Place), Rising: in.Rising, Limit: limit(in.Limit, 20, 50)}
			var evs any
			if in.Detail {
				evs, err = s.eventsDetail(ctx, q)
			} else {
				evs, err = s.briefs(ctx, q)
			}
			if err != nil {
				return eventsOut{}, err
			}
			out := eventsOut{Since: stamp(since), Events: evs}
			if s.status != nil && s.status().Embedder == "none" {
				out.Note = noModel
			}
			return out, nil
		})

	tool(s, "world_event", "One story",
		"One story in full: the event and its articles by outlet country (headline, outlet, language, URL, published), "+
			"copies of one syndicated headline shown once with copies: n; at most 8 per country, 120 in all. "+
			"Use it to see who covers a story and to find sources to cite.",
		func(ctx context.Context, in idIn) (eventDetailOut, error) {
			e, arts, err := s.event(ctx, in.ID)
			if err != nil {
				return eventDetailOut{}, err
			}
			groups, shown := byCountry(arts, 8, 120, func(a model.Article, copies int) articleOut {
				a.EventID = 0
				o := articleOf(a, 0)
				o.Copies = copies
				return o
			})
			return eventDetailOut{Event: s.detailOf(e, arts), Countries: nonNilGroups(groups), Shown: shown, Total: len(arts)}, nil
		})

	tool(s, "world_compare", "How each country tells a story",
		"How each country tells one story: per outlet country, its outlets' headlines and summaries in their own language "+
			"(at most 6 per country, one per outlet first, 30 countries; syndicated copies once, with copies: n). "+
			"sismo does not compare: you do. Say what each country stresses, leaves out or frames differently, translating as needed.",
		func(ctx context.Context, in idIn) (compareOut, error) {
			e, arts, err := s.event(ctx, in.ID)
			if err != nil {
				return compareOut{}, err
			}
			groups, _ := byCountry(arts, 6, 180, func(a model.Article, copies int) compareItem {
				return compareItem{Title: a.Title, Summary: clip(a.Summary, 400), Outlet: a.Source, Lang: a.Lang, URL: a.URL,
					Published: stamp(a.Published), Copies: copies}
			})
			if len(groups) > 30 {
				groups = groups[:30]
			}
			return compareOut{Event: s.detailOf(e, arts), Countries: nonNilGroups(groups)}, nil
		})

	tool(s, "world_search", "Search the news",
		"Search the articles read lately for words (all must appear as whole words in the title or summary), with a summary "+
			"(600 characters at most) and the stories they belong to. Articles of stories covered by 2 outlets or more come first, "+
			"the newest first within each. Use it for a precise subject that world_events does not show; "+
			"search in each language that matters (\"strike\", \"grève\", \"Streik\").",
		func(ctx context.Context, in searchIn) (searchOut, error) {
			return s.search(ctx, in)
		})

	tool(s, "world_status", "sismo's state",
		"sismo's own state: each source (how often it is read, when last, its last error, articles read and stored since start), "+
			"the queue of articles waiting to be grouped (backlog, drain_per_min), the embedder (up, unavailable, failing or none), the last wake of its machine, "+
			"the totals since start, and how many stories were seen in the last 24 hours. Use it when results look thin or stale.",
		func(ctx context.Context, _ struct{}) (statusOut, error) {
			now := s.now()
			out := statusOut{Now: stamp(now), Sources: []sourceOut{}}
			if s.status != nil {
				st := s.status()
				for _, x := range st.Sources {
					out.Sources = append(out.Sources, sourceOut{Name: x.Name, Every: x.Every, LastFetch: stamp(x.LastFetch), LastOK: stamp(x.LastOK),
						LastError: x.LastError, Failures: x.Failures, Fetches: x.Fetches, Fetched: x.Fetched, New: x.New, Changed: x.Changed, Risen: x.Risen})
				}
				out.Fetched, out.New, out.Changed, out.Risen, out.LastPrune = st.Fetched, st.New, st.Changed, st.Risen, stamp(st.Pruned)
				out.Backlog, out.Cluster = st.Backlog, st.ClusterError
				out.Skipped, out.DrainRate, out.Embedder = st.Skipped, st.DrainRate, st.Embedder
				out.HeapMB = float64(st.HeapBytes*10>>20) / 10
				if st.Embedder == "none" {
					out.Note = noModel
				}
			}
			if s.wake != nil {
				if l := s.wake(); !l.At.IsZero() {
					out.Wake = &l
				}
			}
			n, err := s.countEvents(ctx, now.Add(-24*time.Hour))
			if err != nil {
				return out, err
			}
			out.Today = n
			return out, nil
		})
}

func (s *Server) event(ctx context.Context, id int64) (model.Event, []model.Article, error) {
	if id <= 0 {
		return model.Event{}, nil, errors.New("give the id of an event, from world_events or world_search")
	}
	e, arts, err := s.st.Event(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return e, nil, fmt.Errorf("no event %d (it may have been pruned)", id)
	}
	if err != nil {
		return e, nil, fmt.Errorf("event %d: %w", id, err)
	}
	if merged(e) {
		return e, nil, fmt.Errorf("event %d was merged into another one: find it with world_search", id)
	}
	return e, arts, nil
}

func nonNilGroups[T any](g []countryGroup[T]) []countryGroup[T] {
	if g == nil {
		return []countryGroup[T]{}
	}
	return g
}

// search finds articles by whole words: the store's full-text search reads a
// wider net (it also matches inside words' forms and ignores case), then only
// the articles holding every word as a whole word stay. Articles of stories
// covered by 2 outlets or more come first.
func (s *Server) search(ctx context.Context, in searchIn) (searchOut, error) {
	m := newMatcher(in.Query)
	if len(m.exact)+len(m.loose) == 0 {
		return searchOut{}, errors.New("query is empty: give the words to search")
	}
	since, err := parseSince(in.Since, s.now(), 7*24*time.Hour)
	if err != nil {
		return searchOut{}, err
	}
	n := limit(in.Limit, 20, 100)
	arts, err := s.st.Search(ctx, in.Query, since, min(10*n, 1000))
	if err != nil {
		return searchOut{}, err
	}
	arts = slices.DeleteFunc(arts, func(a model.Article) bool { return !m.match(a.Title + "\n" + a.Summary) })
	var ids []int64
	for _, a := range arts {
		if a.EventID != 0 && !slices.Contains(ids, a.EventID) {
			ids = append(ids, a.EventID)
		}
	}
	evs, err := s.eventsByID(ctx, ids)
	if err != nil {
		return searchOut{}, err
	}
	sources := func(a model.Article) int { return evs[a.EventID].Sources }
	if in.MinSources > 0 {
		arts = slices.DeleteFunc(arts, func(a model.Article) bool { return sources(a) < in.MinSources })
	}
	// Stable: the store's order (newest first) stays within each part.
	slices.SortStableFunc(arts, func(a, b model.Article) int {
		return cmp.Compare(boolInt(sources(b) >= 2), boolInt(sources(a) >= 2))
	})
	arts = arts[:min(len(arts), n)]

	out := searchOut{Articles: []articleOut{}, Events: []eventBrief{}}
	ids = ids[:0]
	for _, a := range arts {
		out.Articles = append(out.Articles, articleOf(a, 600))
		if a.EventID != 0 && !slices.Contains(ids, a.EventID) {
			ids = append(ids, a.EventID)
		}
	}
	now := s.now()
	for _, id := range ids[:min(len(ids), 10)] {
		e, earts, err := s.st.Event(ctx, id)
		if err != nil {
			continue
		}
		out.Events = append(out.Events, briefOf(e, earts, now))
	}
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// merged tells an event the clusterer merged into another: emptied, last seen
// at the epoch.
func merged(e model.Event) bool { return e.Articles == 0 && !e.LastSeen.After(time.Unix(0, 0)) }
