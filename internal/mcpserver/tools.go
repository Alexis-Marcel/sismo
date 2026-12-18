package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// --- Inputs and outputs ---

type eventsIn struct {
	Since   string `json:"since,omitempty" jsonschema:"stories seen since then: a duration back from now (6h, 3d) or a time (RFC 3339, YYYY-MM-DD); default 24h"`
	Topic   string `json:"topic,omitempty" jsonschema:"only this topic: geopolitics, politics, economy, tech, ai, science, climate, health, culture, sport, other"`
	Country string `json:"country,omitempty" jsonschema:"only stories covered by outlets of this country (ISO alpha-2, e.g. FR)"`
	Place   string `json:"place,omitempty" jsonschema:"only stories about this country (ISO alpha-2, e.g. UA)"`
	Rising  bool   `json:"rising,omitempty" jsonschema:"only stories whose coverage is growing fast right now"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many, default 20, at most 50"`
}
type eventsOut struct {
	Since  string     `json:"since"`
	Events []eventOut `json:"events"`
}

type idIn struct {
	ID int64 `json:"id" jsonschema:"the event id, from world_events or world_search"`
}
type eventDetailOut struct {
	Event     eventOut                   `json:"event"`
	Countries []countryGroup[articleOut] `json:"by_country" jsonschema:"its articles grouped by outlet country, the most covering first"`
	Shown     int                        `json:"shown"`
	Total     int                        `json:"total"`
}

type compareItem struct {
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
	Outlet  string `json:"outlet"`
	Lang    string `json:"lang,omitempty"`
	URL     string `json:"url"`
}
type compareOut struct {
	Event     eventOut                    `json:"event"`
	Countries []countryGroup[compareItem] `json:"by_country"`
}

type searchIn struct {
	Query string `json:"query" jsonschema:"words that must all appear in the title or summary, in the language of the articles sought"`
	Since string `json:"since,omitempty" jsonschema:"published since then: a duration back from now (6h, 3d) or a time; default 7d"`
	Limit int    `json:"limit,omitempty" jsonschema:"how many articles, default 20, at most 100"`
}
type searchOut struct {
	Articles []articleOut `json:"articles"`
	Events   []eventOut   `json:"events" jsonschema:"the stories these articles belong to"`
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
	Fetched   int         `json:"fetched" jsonschema:"articles read since start, duplicates included"`
	New       int         `json:"new" jsonschema:"articles stored since start"`
	Changed   int         `json:"events_changed"`
	Risen     int         `json:"events_risen"`
	LastPrune string      `json:"last_prune,omitempty"`
	Today     int         `json:"events_24h" jsonschema:"stories seen in the last 24 hours (at most 500 counted)"`
}

// --- Tools ---

func (s *Server) addTools() {
	tool(s, "world_events", "The world's top stories",
		"What is happening in the world: the most important stories (events) seen since a time, highest score first. "+
			"A story groups every article that tells it, in any language; its score grows with distinct outlets, outlet countries and speed. "+
			"Each comes with its id, topic, counts, outlet countries, languages, the countries it is about, and 3 headlines from different countries. "+
			"Use it first for a briefing (\"what happened since yesterday\", \"what is rising now\" with rising: true), "+
			"then world_event or world_compare on an id.",
		func(ctx context.Context, in eventsIn) (eventsOut, error) {
			since, err := parseSince(in.Since, s.now(), 24*time.Hour)
			if err != nil {
				return eventsOut{}, err
			}
			topic, err := checkTopic(in.Topic)
			if err != nil {
				return eventsOut{}, err
			}
			evs, err := s.events(ctx, model.EventQuery{Since: since, Topic: topic, Country: country(in.Country), Place: country(in.Place), Rising: in.Rising, Limit: limit(in.Limit, 20, 50)})
			if err != nil {
				return eventsOut{}, err
			}
			return eventsOut{Since: stamp(since), Events: evs}, nil
		})

	tool(s, "world_event", "One story",
		"One story in full: the event and its articles grouped by outlet country (headline, outlet, language, URL, published), "+
			"at most 8 per country and 120 in all, with the counts of what is left out. Use it to see who covers a story and to find sources to cite.",
		func(ctx context.Context, in idIn) (eventDetailOut, error) {
			e, arts, err := s.event(ctx, in.ID)
			if err != nil {
				return eventDetailOut{}, err
			}
			groups, shown := byCountry(arts, 8, 120, func(a model.Article) articleOut { a.EventID = 0; return articleOf(a, 0) })
			return eventDetailOut{Event: eventOf(e), Countries: nonNilGroups(groups), Shown: shown, Total: len(arts)}, nil
		})

	tool(s, "world_compare", "How each country tells a story",
		"How each country tells one story: for each outlet country, its outlets' headlines and summaries in their own language "+
			"(at most 6 per country, one per outlet first, 30 countries). sismo does not compare: you do. Read them and say what each "+
			"country stresses, leaves out or frames differently (words chosen, who is blamed, what is the news), translating as needed.",
		func(ctx context.Context, in idIn) (compareOut, error) {
			e, arts, err := s.event(ctx, in.ID)
			if err != nil {
				return compareOut{}, err
			}
			groups, _ := byCountry(arts, 6, 180, func(a model.Article) compareItem {
				return compareItem{Title: a.Title, Summary: clip(a.Summary, 400), Outlet: a.Source, Lang: a.Lang, URL: a.URL}
			})
			if len(groups) > 30 {
				groups = groups[:30]
			}
			return compareOut{Event: eventOf(e), Countries: nonNilGroups(groups)}, nil
		})

	tool(s, "world_search", "Search the news",
		"Search the articles read lately for words (all must appear in the title or summary), newest first, with their full summary, "+
			"and the stories they belong to. Use it for a precise subject (a company, a person, a place, a technology) that world_events "+
			"does not show; search in each language that matters (\"strike\", \"grève\", \"Streik\").",
		func(ctx context.Context, in searchIn) (searchOut, error) {
			if strings.TrimSpace(in.Query) == "" {
				return searchOut{}, errors.New("query is empty: give the words to search")
			}
			since, err := parseSince(in.Since, s.now(), 7*24*time.Hour)
			if err != nil {
				return searchOut{}, err
			}
			arts, err := s.st.Search(ctx, in.Query, since, limit(in.Limit, 20, 100))
			if err != nil {
				return searchOut{}, err
			}
			out := searchOut{Articles: []articleOut{}, Events: []eventOut{}}
			var ids []int64
			for _, a := range arts {
				out.Articles = append(out.Articles, articleOf(a, 2000))
				if a.EventID != 0 && !slices.Contains(ids, a.EventID) {
					ids = append(ids, a.EventID)
				}
			}
			for _, id := range ids[:min(len(ids), 20)] {
				e, earts, err := s.st.Event(ctx, id)
				if err != nil {
					continue
				}
				eo := eventOf(e)
				eo.Headlines = sample(earts, 3)
				out.Events = append(out.Events, eo)
			}
			return out, nil
		})

	tool(s, "world_status", "sismo's state",
		"sismo's own state: each source (how often it is read, when last, its last error, articles read and stored), the totals since start, "+
			"and how many stories were seen in the last 24 hours. Use it when results look thin or stale.",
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
			}
			evs, err := s.st.Events(ctx, model.EventQuery{Since: now.Add(-24 * time.Hour), Limit: 500})
			if err != nil {
				return out, err
			}
			out.Today = len(evs)
			return out, nil
		})
}

func (s *Server) event(ctx context.Context, id int64) (model.Event, []model.Article, error) {
	if id <= 0 {
		return model.Event{}, nil, errors.New("give the id of an event, from world_events or world_search")
	}
	e, arts, err := s.st.Event(ctx, id)
	if err != nil {
		return e, nil, fmt.Errorf("no event %d (it may have been pruned): %w", id, err)
	}
	return e, arts, nil
}

func nonNilGroups[T any](g []countryGroup[T]) []countryGroup[T] {
	if g == nil {
		return []countryGroup[T]{}
	}
	return g
}
