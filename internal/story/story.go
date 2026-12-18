// Package story follows the world's stories over weeks. An event lives two
// days; a story (a war, a trade war, an election) lasts weeks and is told by
// a new event every day or so. A storyline links those events: every 15
// minutes the Linker takes the events covered by at least 3 outlets and
// attaches each to the storyline whose recent events it is closest to, or
// starts a storyline when the event is big enough (8 outlets).
//
// Closeness is the cosine of the event's centroid with the mean of the
// storyline's recent event centroids, both centred first: news centroids
// share a common direction (unrelated events reach 0.75 raw cosine with a
// multilingual model), and removing the mean of the active events' centroids
// leaves what sets a story apart. An event is linked once and stays linked;
// its snapshot (title, outlets, countries) is copied into the storyline, so
// the timeline outlives the events the store prunes.
package story

import (
	"context"
	"math"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Entry is one event of a storyline, as last seen.
type Entry struct {
	EventID   int64
	StoryID   int64
	Title     string
	Topic     string
	FirstSeen time.Time
	LastSeen  time.Time
	Sources   int       // distinct outlets
	Countries []string  // outlet countries, most outlets first when known
	Places    []string  // countries it is about, most cited first
	Centroid  []float32 // raw (not centred); may be left out by readers
}

// Line is a storyline: the events telling one story over days.
type Line struct {
	ID        int64
	Title     string // the title of its biggest recent event
	Topic     string // its most covered topic
	FirstSeen time.Time
	LastSeen  time.Time
	Events    int
	Sources   int // outlets summed over its events
}

// Store keeps storylines. internal/store implements it.
type Store interface {
	ActiveEvents(ctx context.Context, since time.Time) ([]model.Event, error)
	// StoryEntries returns the entries last seen since then, centroids
	// included when asked.
	StoryEntries(ctx context.Context, since time.Time, centroids bool) ([]Entry, error)
	// SaveStoryEntries inserts or replaces entries by event id.
	SaveStoryEntries(ctx context.Context, es []Entry) error
	// SaveStoryline inserts the line when its ID is 0 (setting it), else updates it.
	SaveStoryline(ctx context.Context, l *Line) error
	// Storylines returns the lines last seen since then.
	Storylines(ctx context.Context, since time.Time) ([]Line, error)
	// Storyline returns one line and its entries, without centroids, earliest first.
	Storyline(ctx context.Context, id int64) (Line, []Entry, error)
	// PruneStories drops the lines last seen before then, and their entries.
	PruneStories(ctx context.Context, before time.Time) error
}

// Day is 24 hours, the unit of a storyline's life.
const Day = 24 * time.Hour

// Aggregate recomputes a line's counts, dates, title and topic from its
// entries; the title is the biggest event's of its last three days.
func Aggregate(l *Line, es []Entry) {
	if len(es) == 0 {
		return
	}
	l.Events, l.Sources = len(es), 0
	l.FirstSeen, l.LastSeen = es[0].FirstSeen, es[0].LastSeen
	topics := map[string]int{}
	for _, e := range es {
		l.Sources += e.Sources
		if e.FirstSeen.Before(l.FirstSeen) {
			l.FirstSeen = e.FirstSeen
		}
		if e.LastSeen.After(l.LastSeen) {
			l.LastSeen = e.LastSeen
		}
		topics[e.Topic] += e.Sources
	}
	best := -1
	for i, e := range es {
		if e.LastSeen.Before(l.LastSeen.Add(-3 * Day)) {
			continue
		}
		if best < 0 || e.Sources > es[best].Sources || (e.Sources == es[best].Sources && e.LastSeen.After(es[best].LastSeen)) {
			best = i
		}
	}
	l.Title = es[best].Title
	l.Topic = ""
	for t, n := range topics {
		if l.Topic == "" || n > topics[l.Topic] || (n == topics[l.Topic] && t < l.Topic) {
			l.Topic = t
		}
	}
}

// Daily is a storyline's activity: the outlets of its events by the UTC day
// they were first seen, over the n days ending today, the oldest first.
func Daily(es []Entry, now time.Time, n int) []int {
	out := make([]int, n)
	today := now.UTC().Truncate(Day)
	for _, e := range es {
		d := int(today.Sub(e.FirstSeen.UTC().Truncate(Day)) / Day)
		if d >= 0 && d < n {
			out[n-1-d] += e.Sources
		}
	}
	return out
}

// Window sums the outlets of the events first seen in (now-to, now-from].
func Window(es []Entry, now time.Time, from, to time.Duration) int {
	n := 0
	for _, e := range es {
		age := now.Sub(e.FirstSeen)
		if age >= from && age < to {
			n += e.Sources
		}
	}
	return n
}

// Trends a storyline may have.
const (
	New    = "new"    // started less than 36 hours ago
	Rising = "rising" // last 24h well above the two days before
	Steady = "steady"
	Fading = "fading" // last 24h well below the two days before
)

// Trend compares the outlets of the last 24 hours with the daily mean of the
// two days before: rolling windows, so a morning reading is not fooled by a
// nearly empty calendar day.
func Trend(l Line, es []Entry, now time.Time) string {
	if now.Sub(l.FirstSeen) < 36*time.Hour {
		return New
	}
	last := float64(Window(es, now, 0, Day))
	base := float64(Window(es, now, Day, 3*Day)) / 2
	switch {
	case last >= 1.5*base && last >= 3:
		return Rising
	case last <= 0.5*base:
		return Fading
	}
	return Steady
}

// Activity ranks storylines: the outlets of the last day, plus half those of
// the day before.
func Activity(es []Entry, now time.Time) float64 {
	return float64(Window(es, now, 0, Day)) + float64(Window(es, now, Day, 2*Day))/2
}

// DayOf is the day of the story: 1 on the day it started.
func DayOf(l Line, now time.Time) int {
	return int(now.Sub(l.FirstSeen)/Day) + 1
}

// --- vectors ---

func dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

func normalize(v []float64) []float32 {
	var n float64
	for _, x := range v {
		n += x * x
	}
	out := make([]float32, len(v))
	if n == 0 {
		return out
	}
	inv := 1 / math.Sqrt(n)
	for i, x := range v {
		out[i] = float32(x * inv)
	}
	return out
}

// centre subtracts mean (nil: none) and normalises.
func centre(v []float32, mean []float64) []float32 {
	f := make([]float64, len(v))
	for i, x := range v {
		f[i] = float64(x)
		if mean != nil && i < len(mean) {
			f[i] -= mean[i]
		}
	}
	return normalize(f)
}

// meanOf is the mean of the vectors of the most common length.
func meanOf(vs [][]float32) []float64 {
	if len(vs) == 0 {
		return nil
	}
	dim := len(vs[0])
	m := make([]float64, dim)
	n := 0
	for _, v := range vs {
		if len(v) != dim {
			continue
		}
		for i, x := range v {
			m[i] += float64(x)
		}
		n++
	}
	for i := range m {
		m[i] /= float64(n)
	}
	return m
}
