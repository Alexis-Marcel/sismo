package web

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/Alexis-Marcel/sismo/internal/story"
)

// Stories reads the storylines; *store.Store does.
type Stories interface {
	StoryEntries(ctx context.Context, since time.Time, centroids bool) ([]story.Entry, error)
	Storylines(ctx context.Context, since time.Time) ([]story.Line, error)
	Storyline(ctx context.Context, id int64) (story.Line, []story.Entry, error)
}

const (
	storyDays   = 14 // the sparkline's length
	storySince  = 7 * story.Day
	storyLimit  = 20
	storyPerDay = 8 // events a timeline day shows
)

// storyJSON is a storyline as the page shows it.
type storyJSON struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	Topic       string    `json:"topic"`
	Day         int       `json:"day"`
	Trend       string    `json:"trend"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	Events      int       `json:"events"`
	Sources     int       `json:"sources"`
	Last24h     int       `json:"sources_24h"`
	Daily       []int     `json:"daily"` // outlets per UTC day, the oldest first
	LatestEvent int64     `json:"latest_event"`
}

func storyOf(l story.Line, es []story.Entry, now time.Time) storyJSON {
	return storyJSON{ID: l.ID, Title: l.Title, Topic: l.Topic, Day: story.DayOf(l, now), Trend: story.Trend(l, es, now),
		FirstSeen: l.FirstSeen, LastSeen: l.LastSeen, Events: l.Events, Sources: l.Sources,
		Last24h: int(math.Round(story.Window(es, now, 0, story.Day))), Daily: story.Daily(es, now, storyDays),
		LatestEvent: story.Latest(es)}
}

// stories serves the storylines of the last 7 days told by at least two
// events, the most active first. A store without storylines serves none.
func (o Options) stories(w http.ResponseWriter, r *http.Request) {
	now := o.Now()
	out := []storyJSON{}
	if o.Stories != nil {
		lines, err := o.Stories.Storylines(r.Context(), now.Add(-storySince))
		if err != nil {
			fail(w, err)
			return
		}
		entries, err := o.Stories.StoryEntries(r.Context(), now.Add(-storyDays*story.Day), false)
		if err != nil {
			fail(w, err)
			return
		}
		by := story.ByStory(entries)
		lines = slices.DeleteFunc(lines, func(l story.Line) bool { return l.Events < 2 })
		story.Rank(lines, by, now)
		for _, l := range lines[:min(len(lines), storyLimit)] {
			out = append(out, storyOf(l, by[l.ID], now))
		}
	}
	send(w, map[string]any{"now": now.UTC(), "days": storyDays, "stories": out})
}

// storyEvent is one event of a timeline day.
type storyEvent struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Sources   int       `json:"sources"`
	Places    []string  `json:"places"`
	Countries int       `json:"countries"`
	FirstSeen time.Time `json:"first_seen"`
}

// storyDay is one UTC day of a storyline.
type storyDay struct {
	Day     string       `json:"day"`
	Sources int          `json:"sources"`
	Events  []storyEvent `json:"events"`
	More    int          `json:"more"` // smaller events of the day left out
}

func (o Options) story(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if o.Stories == nil {
		http.Error(w, "no such story", http.StatusNotFound)
		return
	}
	l, es, err := o.Stories.Storyline(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "no such story", http.StatusNotFound)
			return
		}
		fail(w, err)
		return
	}
	send(w, map[string]any{"story": storyOf(l, es, o.Now()), "timeline": timeline(es, storyPerDay)})
}

// timeline is the storyline's days, the newest first, at most perDay events each.
func timeline(es []story.Entry, perDay int) []storyDay {
	days := story.Days(es, perDay)
	out := make([]storyDay, 0, len(days))
	for _, d := range days {
		o := storyDay{Day: d.Day, Sources: d.Sources, More: d.More, Events: []storyEvent{}}
		for _, e := range d.Entries {
			o.Events = append(o.Events, storyEvent{ID: e.EventID, Title: e.Title, Sources: e.Sources,
				Places: nonNil(e.Places[:min(3, len(e.Places))]), Countries: len(e.Countries), FirstSeen: e.FirstSeen})
		}
		out = append(out, o)
	}
	return out
}
