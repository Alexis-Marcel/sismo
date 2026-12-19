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

// mergeTouched merges each touched event of two articles or more with any
// indexed event of two articles or more whose centroid reaches the merge
// threshold, into the older (smaller ID) one. Candidates come from one scan
// of the index and from the batch itself. It returns the events emptied.
func (c *Clusterer) mergeTouched(ctx context.Context, b *batch, now time.Time) (gone []*state, err error) {
	ids := slices.Sorted(maps.Keys(b.touched)) // a stable order, for reproducible merges
	qs := map[int64]*query{}
	var scan []*query
	for _, id := range ids {
		if s := b.touched[id]; s.indexed && s.ev.Articles >= 2 {
			q := &query{sketch: sketch(s.ev.Centroid), cut: cutFor(c.opts.MergeThreshold), skip: id}
			qs[id] = q
			scan = append(scan, q)
		}
	}
	if err := c.scan(ctx, scan, now.Add(-c.opts.Window), 2); err != nil {
		return nil, fmt.Errorf("cluster: scan index: %w", err)
	}
	dropped := map[int64]bool{}
	for _, id := range ids {
		s := b.touched[id]
		if s == nil || !s.indexed || s.ev.Articles < 2 {
			continue // merged away, or not open to merges
		}
		var found []int64
		for _, f := range qs[id].found {
			found = append(found, f.id)
		}
		for {
			o, err := c.closest(ctx, b, s, found, dropped)
			if err != nil {
				return gone, err
			}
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
			dropped[drop.ev.ID] = true
			delete(b.touched, drop.ev.ID)
			delete(b.near, drop.ev.ID)
			b.touched[keep.ev.ID] = keep
			if q := qs[drop.ev.ID]; q != nil {
				for _, f := range q.found {
					found = append(found, f.id)
				}
			}
			s = keep
		}
	}
	return gone, nil
}

// closest is the event other than s, of two articles or more, whose centroid
// reaches the merge threshold, the most similar; nil if none. It looks among
// the batch's events and the found ones, read from the store if needed.
func (c *Clusterer) closest(ctx context.Context, b *batch, s *state, found []int64, dropped map[int64]bool) (*state, error) {
	var best *state
	bestSim := c.opts.MergeThreshold
	try := func(o *state) {
		if o == s || dropped[o.ev.ID] || !o.indexed || o.ev.Articles < 2 {
			return
		}
		if fastDot(s.ev.Centroid, o.ev.Centroid) < bestSim-dotSlack {
			return // far below the bar: the exact product cannot reach it
		}
		if sim := dot(s.ev.Centroid, o.ev.Centroid); sim >= bestSim {
			best, bestSim = o, sim
		}
	}
	for _, id := range slices.Sorted(maps.Keys(b.touched)) {
		try(b.touched[id])
	}
	var missing []int64
	for _, id := range found {
		switch {
		case dropped[id] || b.touched[id] != nil:
		case b.near[id] != nil:
			try(b.near[id])
		default:
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		xs, err := c.st.Indexed(ctx, missing)
		if err != nil {
			return nil, fmt.Errorf("cluster: merge: %w", err)
		}
		for _, x := range xs {
			o := fromIndex(x)
			try(o)
			if best == o {
				b.near[o.ev.ID] = o
			}
		}
	}
	return best, nil
}

// absorb moves drop's articles into keep, and empties drop in the store (it
// cannot be deleted there) and takes it out of the index.
func (c *Clusterer) absorb(ctx context.Context, keep, drop *state) error {
	if err := c.st.MoveArticles(ctx, drop.ev.ID, keep.ev.ID); err != nil {
		return fmt.Errorf("cluster: merge: %w", err)
	}
	if len(keep.ev.Centroid) == len(drop.ev.Centroid) {
		sum := make([]float64, len(keep.ev.Centroid))
		var n float64
		for i := range sum {
			sum[i] = float64(keep.ev.Centroid[i])*keep.norm + float64(drop.ev.Centroid[i])*drop.norm
			n += sum[i] * sum[i]
		}
		cen := make([]float32, len(sum))
		for i, x := range sum {
			cen[i] = float32(x)
		}
		keep.ev.Centroid, keep.norm = embed.Normalize(cen), math.Sqrt(n)
	}
	keep.ev.Articles += drop.ev.Articles
	if drop.ev.FirstSeen.Before(keep.ev.FirstSeen) {
		keep.ev.FirstSeen = drop.ev.FirstSeen
	}
	if drop.ev.LastSeen.After(keep.ev.LastSeen) {
		keep.ev.LastSeen = drop.ev.LastSeen
	}
	// drop's headline competes with keep's.
	if drop.ev.Title != "" {
		h := candidate{id: drop.titleID, title: drop.ev.Title}
		if drop.titleID != 0 {
			vs, err := c.st.Vectors(ctx, []int64{drop.titleID})
			if err != nil {
				return fmt.Errorf("cluster: merge: %w", err)
			}
			if m, ok := vs[drop.titleID]; ok {
				h.vec, h.lang = m.Vec, m.Lang
			}
		}
		keep.heads = append(keep.heads, h)
	}
	keep.heads = append(keep.heads, drop.heads...)
	keep.loaded, keep.members = false, nil // its members are read again if needed

	drop.ev.Articles, drop.ev.Sources, drop.ev.Score, drop.ev.Velocity, drop.ev.Rising = 0, 0, 0, 0, false
	drop.ev.FirstSeen, drop.ev.LastSeen = emptied, emptied
	drop.indexed = false
	if err := c.st.SaveEvent(ctx, &drop.ev); err != nil {
		return fmt.Errorf("cluster: merge: %w", err)
	}
	if err := c.st.DropIndex(ctx, []int64{drop.ev.ID}); err != nil {
		return fmt.Errorf("cluster: merge: %w", err)
	}
	return nil
}

// Cohesion is how tightly an indexed event's articles agree: the mean cosine
// of its members with its centroid (the length of their mean vector), 1 for
// a single article. ok is false for an event not in the index.
func (c *Clusterer) Cohesion(id int64) (coh float64, ok bool) {
	if c.st == nil {
		return 0, false
	}
	xs, err := c.st.Indexed(context.Background(), []int64{id})
	if err != nil || len(xs) == 0 || xs[0].Event.Articles == 0 {
		return 0, false
	}
	return xs[0].Entry.Norm / float64(xs[0].Event.Articles), true
}
