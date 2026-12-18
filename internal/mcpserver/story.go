package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/story"
)

// storyReader is the store's storylines, when it keeps them.
type storyReader interface {
	StoryEntries(ctx context.Context, since time.Time, centroids bool) ([]story.Entry, error)
	Storylines(ctx context.Context, since time.Time) ([]story.Line, error)
	Storyline(ctx context.Context, id int64) (story.Line, []story.Entry, error)
}

const storyDays = 14 // the daily series' length

type storiesIn struct {
	Since     string `json:"since,omitempty" jsonschema:"stories seen since: 3d, 14d or a time (RFC 3339, YYYY-MM-DD); default 7d"`
	Topic     string `json:"topic,omitempty" jsonschema:"geopolitics, politics, economy, tech, ai, science, climate, health, culture, sport or other"`
	Limit     int    `json:"limit,omitempty" jsonschema:"default 10, at most 30"`
	MinEvents int    `json:"min_events,omitempty" jsonschema:"only stories told by at least this many events; default 2 (1 shows one-event stories too)"`
}

type storyOut struct {
	ID          int64  `json:"id"`
	Title       string `json:"title" jsonschema:"the headline of its biggest recent event"`
	Topic       string `json:"topic"`
	Day         int    `json:"day" jsonschema:"day of the story in UTC calendar days: 1 on the day it started"`
	Trend       string `json:"trend" jsonschema:"new (under 36h), rising, steady or fading: outlets of the last 24h vs the daily mean of the 2 days before"`
	FirstSeen   string `json:"first_seen"`
	LastSeen    string `json:"last_seen"`
	Events      int    `json:"events"`
	Sources     int    `json:"sources" jsonschema:"outlets summed over its events"`
	Last24h     int    `json:"sources_24h" jsonschema:"outlets of the last 24h (an event's outlets spread over its life)"`
	Daily       []int  `json:"daily" jsonschema:"outlets per UTC day over 14 days, the oldest first, today last (partial); an event's outlets spread over its life"`
	LatestEvent int64  `json:"latest_event" jsonschema:"its newest event, for world_event"`
}

type storiesOut struct {
	Since   string     `json:"since"`
	Stories []storyOut `json:"stories"`
}

type storyEventOut struct {
	ID        int64    `json:"id" jsonschema:"event id; events older than the retention are gone from world_event"`
	Title     string   `json:"title"`
	Sources   int      `json:"sources"`
	Places    []string `json:"places" jsonschema:"the 3 countries it is most about (ISO alpha-2)"`
	Countries int      `json:"countries" jsonschema:"distinct outlet countries"`
	FirstSeen string   `json:"first_seen"`
}

type storyDayOut struct {
	Day     string          `json:"day"`
	Sources int             `json:"sources"`
	Events  []storyEventOut `json:"events"`
	More    int             `json:"more,omitempty" jsonschema:"smaller events of that day left out"`
}

type storyDetailOut struct {
	Story    storyOut      `json:"story"`
	Timeline []storyDayOut `json:"timeline" jsonschema:"days, the newest first"`
}

func (s *Server) addStories() {
	tool(s, "world_stories", "Stories over weeks",
		"The world's long-running stories (a war, a trade war, an election): each links the events telling it day after day. "+
			"Ranked by recent activity; each gives its day (\"day 3 of …\"), trend (new, rising, steady, fading), outlets per day "+
			"over 14 days and its newest event. Use it in a briefing to follow up stories (\"day 12 of the strike, fading\"), "+
			"then world_story for one's timeline.",
		func(ctx context.Context, in storiesIn) (storiesOut, error) {
			sr, err := s.stories()
			if err != nil {
				return storiesOut{}, err
			}
			now := s.now()
			since, err := parseSince(in.Since, now, 7*story.Day)
			if err != nil {
				return storiesOut{}, err
			}
			topic, err := checkTopic(in.Topic)
			if err != nil {
				return storiesOut{}, err
			}
			lines, err := sr.Storylines(ctx, since)
			if err != nil {
				return storiesOut{}, err
			}
			entries, err := sr.StoryEntries(ctx, now.Add(-storyDays*story.Day), false)
			if err != nil {
				return storiesOut{}, err
			}
			by := map[int64][]story.Entry{}
			for _, e := range entries {
				by[e.StoryID] = append(by[e.StoryID], e)
			}
			minEvents := cmp.Or(in.MinEvents, 2)
			lines = slices.DeleteFunc(lines, func(l story.Line) bool { return (topic != "" && l.Topic != topic) || l.Events < minEvents })
			act := make(map[int64]float64, len(lines))
			for _, l := range lines {
				act[l.ID] = story.Activity(by[l.ID], now)
			}
			slices.SortFunc(lines, func(a, b story.Line) int {
				return cmp.Or(cmp.Compare(act[b.ID], act[a.ID]), b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.ID, b.ID))
			})
			out := storiesOut{Since: stamp(since), Stories: []storyOut{}}
			for _, l := range lines[:min(len(lines), limit(in.Limit, 10, 30))] {
				out.Stories = append(out.Stories, storyOf(l, by[l.ID], now))
			}
			return out, nil
		})

	tool(s, "world_story", "One story over time",
		"One long-running story from world_stories: its timeline, the newest day first, each day with its outlets and its events "+
			"(id, title, outlets, the countries it is about, outlet countries). Open an event with world_event while it is recent.",
		func(ctx context.Context, in idIn) (storyDetailOut, error) {
			sr, err := s.stories()
			if err != nil {
				return storyDetailOut{}, err
			}
			if in.ID <= 0 {
				return storyDetailOut{}, errors.New("give the id of a story, from world_stories")
			}
			l, es, err := sr.Storyline(ctx, in.ID)
			if err != nil {
				return storyDetailOut{}, fmt.Errorf("no story %d: %w", in.ID, err)
			}
			now := s.now()
			return storyDetailOut{Story: storyOf(l, es, now), Timeline: timeline(es, 8)}, nil
		})
}

func (s *Server) stories() (storyReader, error) {
	if sr, ok := s.st.(storyReader); ok {
		return sr, nil
	}
	return nil, errors.New("this store keeps no stories")
}

func storyOf(l story.Line, es []story.Entry, now time.Time) storyOut {
	o := storyOut{ID: l.ID, Title: l.Title, Topic: l.Topic, Day: story.DayOf(l, now), Trend: story.Trend(l, es, now),
		FirstSeen: stamp(l.FirstSeen), LastSeen: stamp(l.LastSeen), Events: l.Events, Sources: l.Sources,
		Last24h: int(math.Round(story.Window(es, now, 0, story.Day))), Daily: story.Daily(es, now, storyDays)}
	var latest time.Time
	for _, e := range es {
		if !e.FirstSeen.Before(latest) {
			latest, o.LatestEvent = e.FirstSeen, e.EventID
		}
	}
	return o
}

// timeline groups the entries by UTC day, the newest day first, each day's
// biggest events first, at most perDay of them.
func timeline(es []story.Entry, perDay int) []storyDayOut {
	days := map[string]*storyDayOut{}
	var order []string
	es = slices.Clone(es)
	slices.SortFunc(es, func(a, b story.Entry) int {
		return cmp.Or(cmp.Compare(b.Sources, a.Sources), a.FirstSeen.Compare(b.FirstSeen))
	})
	for _, e := range es {
		k := e.FirstSeen.UTC().Format(time.DateOnly)
		d := days[k]
		if d == nil {
			d = &storyDayOut{Day: k}
			days[k] = d
			order = append(order, k)
		}
		d.Sources += e.Sources
		if len(d.Events) == perDay {
			d.More++
			continue
		}
		d.Events = append(d.Events, storyEventOut{ID: e.EventID, Title: clip(e.Title, 160), Sources: e.Sources,
			Places: nonNil(e.Places[:min(3, len(e.Places))]), Countries: len(e.Countries), FirstSeen: stamp(e.FirstSeen)})
	}
	slices.Sort(order)
	slices.Reverse(order)
	out := make([]storyDayOut, 0, len(order))
	for _, k := range order {
		out = append(out, *days[k])
	}
	return out
}
