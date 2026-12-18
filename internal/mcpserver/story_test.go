package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/story"
)

// storyStore adds storylines to the fake store.
type storyStore struct {
	*fakeStore
	lines   []story.Line
	entries []story.Entry
}

func (s *storyStore) StoryEntries(_ context.Context, since time.Time, _ bool) ([]story.Entry, error) {
	var out []story.Entry
	for _, e := range s.entries {
		if !e.LastSeen.Before(since) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *storyStore) Storylines(_ context.Context, since time.Time) ([]story.Line, error) {
	var out []story.Line
	for _, l := range s.lines {
		if !l.LastSeen.Before(since) {
			out = append(out, l)
		}
	}
	return out, nil
}

func (s *storyStore) Storyline(_ context.Context, id int64) (story.Line, []story.Entry, error) {
	for _, l := range s.lines {
		if l.ID == id {
			var es []story.Entry
			for _, e := range s.entries {
				if e.StoryID == id {
					es = append(es, e)
				}
			}
			return l, es, nil
		}
	}
	return story.Line{}, nil, errors.New("not found")
}

func TestStories(t *testing.T) {
	h := func(n int) time.Time { return now.Add(-time.Duration(n) * time.Hour) }
	st := &storyStore{fakeStore: world(),
		lines: []story.Line{
			{ID: 1, Title: "Long strike", Topic: "politics", FirstSeen: h(100), LastSeen: h(1), Events: 3, Sources: 25},
			{ID: 2, Title: "Summit", Topic: "geopolitics", FirstSeen: h(10), LastSeen: h(2), Events: 1, Sources: 30},
			{ID: 3, Title: "Old war", Topic: "geopolitics", FirstSeen: h(400), LastSeen: h(300), Events: 1, Sources: 50},
		},
		entries: []story.Entry{
			{EventID: 11, StoryID: 1, Title: "Strike begins", FirstSeen: h(100), LastSeen: h(90), Sources: 10, Places: []string{"FR"}, Countries: []string{"FR"}},
			{EventID: 12, StoryID: 1, Title: "Strike spreads", FirstSeen: h(40), LastSeen: h(30), Sources: 12, Places: []string{"FR", "BE"}, Countries: []string{"BE", "FR"}},
			{EventID: 13, StoryID: 1, Title: "Strike, talks", FirstSeen: h(5), LastSeen: h(1), Sources: 3, Places: []string{"FR"}, Countries: []string{"FR"}},
			{EventID: 21, StoryID: 2, Title: "Summit opens", FirstSeen: h(10), LastSeen: h(2), Sources: 30},
		}}
	_, c := connect(t, st, nil)

	var out storiesOut
	if e := c.call("world_stories", map[string]any{"min_events": 1}, &out); e != "" {
		t.Fatal(e)
	}
	if len(out.Stories) != 2 || out.Stories[0].ID != 2 || out.Stories[1].ID != 1 {
		t.Fatalf("stories %+v", out.Stories)
	}
	s := out.Stories[1]
	if s.Day != 5 || s.Trend != story.Fading || s.Last24h != 3 || s.LatestEvent != 13 || len(s.Daily) != 14 || s.Daily[13] != 3 {
		t.Fatalf("strike %+v", s)
	}
	if out.Stories[0].Trend != story.New {
		t.Fatalf("summit %+v", out.Stories[0])
	}
	if e := c.call("world_stories", map[string]any{}, &out); e != "" || len(out.Stories) != 1 || out.Stories[0].ID != 1 {
		t.Fatalf("default min_events: %s %+v", e, out.Stories)
	}
	if e := c.call("world_stories", map[string]any{"topic": "politics", "since": "30d"}, &out); e != "" || len(out.Stories) != 1 || out.Stories[0].ID != 1 {
		t.Fatalf("by topic: %s %+v", e, out.Stories)
	}

	var d storyDetailOut
	if e := c.call("world_story", map[string]any{"id": 1}, &d); e != "" {
		t.Fatal(e)
	}
	if d.Story.Title != "Long strike" || len(d.Timeline) != 3 || d.Timeline[0].Events[0].ID != 13 || d.Timeline[2].Events[0].ID != 11 ||
		d.Timeline[1].Events[0].Countries != 2 || len(d.Timeline[1].Events[0].Places) != 2 {
		t.Fatalf("timeline %+v", d)
	}
	if e := c.call("world_story", map[string]any{"id": 99}, &d); e == "" {
		t.Fatal("no error for a missing story")
	}

	// A store without stories says so.
	_, c2 := connect(t, world(), nil)
	if e := c2.call("world_stories", map[string]any{}, &out); e == "" {
		t.Fatal("no error without stories")
	}
}
