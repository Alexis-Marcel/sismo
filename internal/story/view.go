package story

import (
	"cmp"
	"slices"
	"time"
)

// ByStory groups entries by their storyline.
func ByStory(es []Entry) map[int64][]Entry {
	by := map[int64][]Entry{}
	for _, e := range es {
		by[e.StoryID] = append(by[e.StoryID], e)
	}
	return by
}

// Rank sorts lines in place, the most active first (see Activity), then the
// most recently seen, then by id; by holds each line's entries (ByStory).
func Rank(lines []Line, by map[int64][]Entry, now time.Time) {
	act := make(map[int64]float64, len(lines))
	for _, l := range lines {
		act[l.ID] = Activity(by[l.ID], now)
	}
	slices.SortFunc(lines, func(a, b Line) int {
		return cmp.Or(cmp.Compare(act[b.ID], act[a.ID]), b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.ID, b.ID))
	})
}

// Latest is the id of the newest entry's event, 0 for none.
func Latest(es []Entry) int64 {
	var id int64
	var latest time.Time
	for _, e := range es {
		if !e.FirstSeen.Before(latest) {
			latest, id = e.FirstSeen, e.EventID
		}
	}
	return id
}

// DayGroup is one UTC day of a storyline's timeline.
type DayGroup struct {
	Day     string  // YYYY-MM-DD
	Sources int     // outlets summed over all the day's entries
	Entries []Entry // the biggest first, at most perDay
	More    int     // entries left out
}

// Days groups the entries by UTC day, the newest day first, each day's
// biggest events first (the earliest first on a tie), at most perDay of them.
func Days(es []Entry, perDay int) []DayGroup {
	es = slices.Clone(es)
	slices.SortFunc(es, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(b.Sources, a.Sources), a.FirstSeen.Compare(b.FirstSeen))
	})
	days := map[string]*DayGroup{}
	var order []string
	for _, e := range es {
		k := e.FirstSeen.UTC().Format(time.DateOnly)
		d := days[k]
		if d == nil {
			d = &DayGroup{Day: k}
			days[k] = d
			order = append(order, k)
		}
		d.Sources += e.Sources
		if len(d.Entries) == perDay {
			d.More++
			continue
		}
		d.Entries = append(d.Entries, e)
	}
	slices.Sort(order)
	slices.Reverse(order)
	out := make([]DayGroup, 0, len(order))
	for _, k := range order {
		out = append(out, *days[k])
	}
	return out
}
