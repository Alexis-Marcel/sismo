package web

import (
	"context"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/Alexis-Marcel/sismo/internal/story"
)

// fakeStories keeps two storylines: 1 quiet for days, 2 busy today.
type fakeStories struct{ since time.Time }

var storyEntries = []story.Entry{
	{EventID: 11, StoryID: 1, Title: "Strike day one", FirstSeen: now.Add(-5 * story.Day), LastSeen: now.Add(-5 * story.Day), Sources: 4},
	{EventID: 12, StoryID: 1, Title: "Strike goes on", FirstSeen: now.Add(-4 * story.Day), LastSeen: now.Add(-4 * story.Day), Sources: 3},
	{EventID: 21, StoryID: 2, Title: "Talks open", FirstSeen: now.Add(-30 * time.Hour), LastSeen: now.Add(-29 * time.Hour), Sources: 5, Places: []string{"UA", "RU", "TR", "US"}},
	{EventID: 22, StoryID: 2, Title: "Talks stall", FirstSeen: now.Add(-3 * time.Hour), LastSeen: now.Add(-time.Hour), Sources: 30, Countries: []string{"FR", "GB"}},
	{EventID: 23, StoryID: 2, Title: "Talks side note", FirstSeen: now.Add(-2 * time.Hour), LastSeen: now.Add(-time.Hour), Sources: 2},
	{EventID: 31, StoryID: 3, Title: "One-event story", FirstSeen: now.Add(-time.Hour), LastSeen: now.Add(-time.Hour), Sources: 9},
}

var storyLines = []story.Line{
	{ID: 1, Title: "Strike", Topic: "economy", FirstSeen: now.Add(-5 * story.Day), LastSeen: now.Add(-4 * story.Day), Events: 2, Sources: 7},
	{ID: 2, Title: "Talks", Topic: "geopolitics", FirstSeen: now.Add(-30 * time.Hour), LastSeen: now.Add(-time.Hour), Events: 3, Sources: 37},
	{ID: 3, Title: "One-event story", Topic: "other", FirstSeen: now.Add(-time.Hour), LastSeen: now.Add(-time.Hour), Events: 1, Sources: 9},
}

func (f *fakeStories) StoryEntries(_ context.Context, since time.Time, _ bool) ([]story.Entry, error) {
	var out []story.Entry
	for _, e := range storyEntries {
		if !e.LastSeen.Before(since) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStories) Storylines(_ context.Context, since time.Time) ([]story.Line, error) {
	f.since = since
	return storyLines, nil
}

func (f *fakeStories) Storyline(_ context.Context, id int64) (story.Line, []story.Entry, error) {
	for _, l := range storyLines {
		if l.ID == id {
			var es []story.Entry
			for _, e := range storyEntries {
				if e.StoryID == id {
					es = append(es, e)
				}
			}
			return l, es, nil
		}
	}
	return story.Line{}, nil, store.ErrNotFound
}

func TestStories(t *testing.T) {
	fs := &fakeStories{}
	ts, _ := serve(t, Options{Stories: fs})
	var got struct {
		Days    int         `json:"days"`
		Stories []storyJSON `json:"stories"`
	}
	if code := getJSON(t, ts.URL+"/api/stories", &got); code != 200 {
		t.Fatal(code)
	}
	if !fs.since.Equal(now.Add(-7 * story.Day)) {
		t.Errorf("since %v", fs.since)
	}
	if len(got.Stories) != 2 {
		t.Fatalf("want the two stories of 2+ events, got %+v", got.Stories)
	}
	s := got.Stories[0]
	if s.ID != 2 || s.Day != 2 || s.LatestEvent != 23 || len(s.Daily) != 14 || s.Daily[13] == 0 || s.Last24h == 0 {
		t.Errorf("the busy story first, with its day, newest event and series: %+v", s)
	}
	if got.Stories[1].ID != 1 || got.Stories[1].Day != 6 {
		t.Errorf("then the quiet one: %+v", got.Stories[1])
	}
	if got.Days != 14 {
		t.Errorf("days %d", got.Days)
	}
}

func TestStory(t *testing.T) {
	ts, _ := serve(t, Options{Stories: &fakeStories{}})
	var got struct {
		Story    storyJSON  `json:"story"`
		Timeline []storyDay `json:"timeline"`
	}
	if code := getJSON(t, ts.URL+"/api/story/2", &got); code != 200 {
		t.Fatal(code)
	}
	if got.Story.ID != 2 || len(got.Timeline) != 2 {
		t.Fatalf("%+v", got)
	}
	today := got.Timeline[0]
	if today.Day != "2026-12-18" || today.Sources != 32 || len(today.Events) != 2 || today.Events[0].ID != 22 || today.Events[0].Countries != 2 {
		t.Errorf("today first, its biggest event first: %+v", today)
	}
	if p := got.Timeline[1].Events[0].Places; len(p) != 3 || p[0] != "UA" {
		t.Errorf("at most 3 places: %v", p)
	}
	if code := getJSON(t, ts.URL+"/api/story/99", nil); code != 404 {
		t.Errorf("unknown story: %d", code)
	}
	if code := getJSON(t, ts.URL+"/api/story/x", nil); code != 400 {
		t.Errorf("bad id: %d", code)
	}
}

// A store without storylines (or a fresh one) serves none, and the page still works.
func TestNoStories(t *testing.T) {
	ts, _ := serve(t, Options{})
	var got struct {
		Stories []storyJSON `json:"stories"`
	}
	if code := getJSON(t, ts.URL+"/api/stories", &got); code != 200 || got.Stories == nil || len(got.Stories) != 0 {
		t.Errorf("%d %+v", code, got)
	}
	if code := getJSON(t, ts.URL+"/api/story/1", nil); code != 404 {
		t.Errorf("story without storylines: %d", code)
	}
}

func TestTimelineMore(t *testing.T) {
	var es []story.Entry
	for i := range 5 {
		es = append(es, story.Entry{EventID: int64(i), FirstSeen: now.Add(-time.Duration(i) * time.Minute), Sources: i + 1})
	}
	tl := timeline(es, 3)
	if len(tl) != 1 || len(tl[0].Events) != 3 || tl[0].More != 2 || tl[0].Sources != 15 || tl[0].Events[0].ID != 4 {
		t.Errorf("%+v", tl)
	}
}
