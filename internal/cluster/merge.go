package cluster

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
)

// An article joins an event only if it is close to both its centroid and its
// first article (the seed), so the same story may open two events: a second
// headline far enough from the first one's wording seeds its own, then both
// gather the same coverage. Their centroids end up nearly equal (0.90 and
// 0.93 for the Crimean bridge and the Epstein veto in a real run, while the
// closest distinct stories, two central banks raising rates, stay at 0.63).
// After each batch, an event touched whose centroid is that close to another
// is merged into the older one. Only events of two articles or more merge: a
// lone article that close to an event was kept out by the seed bar, and a
// merge must not undo that (it would also cost a pass over every event for
// each of the many single-article ones).

// DefaultMergeThreshold is the centroid cosine from which two events are one.
const DefaultMergeThreshold = 0.85

// emptied is the LastSeen an absorbed event is saved with: it no longer
// counts as active, is never listed and is pruned first.
var emptied = time.Unix(0, 0).UTC()

// mergeTouched merges each touched event with any active event whose centroid
// reaches the merge threshold, into the older (smaller ID) one. It returns
// the events that took others in and those emptied.
func (c *Clusterer) mergeTouched(ctx context.Context, touched map[int64]*state) (gone []*state, err error) {
	ids := slices.Sorted(maps.Keys(touched)) // a stable order, for reproducible merges
	for _, id := range ids {
		s := touched[id]
		if s == nil || s.ev.Articles < 2 {
			continue
		}
		if c.events[id] != s {
			continue // already merged away, or not kept
		}
		for {
			o := c.closest(s)
			if o == nil {
				break
			}
			keep, drop := s, o
			if o.ev.ID < s.ev.ID {
				keep, drop = o, s
			}
			if err := c.absorb(ctx, keep, drop); err != nil {
				return gone, err
			}
			gone = append(gone, drop)
			delete(touched, drop.ev.ID)
			touched[keep.ev.ID] = keep
			s = keep
		}
	}
	return gone, nil
}

// closest is the active event other than s whose centroid reaches the merge
// threshold, the most similar; nil if none.
func (c *Clusterer) closest(s *state) *state {
	var best *state
	bestSim := c.opts.MergeThreshold
	for _, o := range c.events {
		if o == s || o.ev.Articles < 2 {
			continue
		}
		if fastDot(s.ev.Centroid, o.ev.Centroid) < bestSim-dotSlack {
			continue // far below the bar: the exact product cannot reach it
		}
		if sim := dot(s.ev.Centroid, o.ev.Centroid); sim >= bestSim {
			best, bestSim = o, sim
		}
	}
	return best
}

// absorb moves drop's articles and memory into keep, and empties drop in the
// store (it cannot be deleted there).
func (c *Clusterer) absorb(ctx context.Context, keep, drop *state) error {
	_, arts, err := c.st.Event(ctx, drop.ev.ID)
	if err != nil {
		return fmt.Errorf("cluster: merge: %w", err)
	}
	for _, a := range arts {
		if err := c.st.Assign(ctx, a.ID, keep.ev.ID); err != nil {
			return fmt.Errorf("cluster: merge: %w", err)
		}
	}
	if len(keep.sum) == len(drop.sum) {
		for i, x := range drop.sum {
			keep.sum[i] += x
		}
		cen := make([]float32, len(keep.sum))
		for i, x := range keep.sum {
			cen[i] = float32(x)
		}
		keep.ev.Centroid = embed.Normalize(cen)
	}
	keep.ev.Articles += drop.ev.Articles
	if drop.ev.FirstSeen.Before(keep.ev.FirstSeen) {
		keep.ev.FirstSeen = drop.ev.FirstSeen
	}
	if drop.ev.LastSeen.After(keep.ev.LastSeen) {
		keep.ev.LastSeen = drop.ev.LastSeen
	}
	for k, v := range drop.copies {
		if _, ok := keep.copies[k]; !ok {
			keep.copies[k] = v
		}
	}
	for _, m := range []struct{ to, from map[string]bool }{
		{keep.sources, drop.sources}, {keep.countries, drop.countries}, {keep.langs, drop.langs},
	} {
		for k := range m.from {
			m.to[k] = true
		}
	}
	for _, m := range []struct{ to, from map[string]int }{
		{keep.places, drop.places}, {keep.hints, drop.hints}, {keep.votes, drop.votes},
	} {
		for k, n := range m.from {
			m.to[k] += n
		}
	}
	keep.arrivals = append(keep.arrivals, drop.arrivals...)
	keep.titles = append(keep.titles, drop.titles...)
	if room := maxMembers - len(keep.members); room > 0 {
		keep.members = append(keep.members, drop.members[:min(room, len(drop.members))]...)
	}

	delete(c.events, drop.ev.ID)
	drop.ev.Articles, drop.ev.Sources, drop.ev.Score, drop.ev.Velocity, drop.ev.Rising = 0, 0, 0, 0, false
	drop.ev.FirstSeen, drop.ev.LastSeen = emptied, emptied
	if err := c.st.SaveEvent(ctx, &drop.ev); err != nil {
		return fmt.Errorf("cluster: merge: %w", err)
	}
	return nil
}

// Cohesion is how tightly an active event's articles agree: the mean cosine
// of its members with its centroid (the length of their mean vector), 1 for a
// single article. ok is false for an event not in memory.
func (c *Clusterer) Cohesion(id int64) (coh float64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.events[id]
	if s == nil || s.ev.Articles == 0 {
		return 0, false
	}
	return cohesion(s), true
}

func cohesion(s *state) float64 {
	var n float64
	for _, x := range s.sum {
		n += x * x
	}
	return math.Sqrt(n) / float64(s.ev.Articles)
}
