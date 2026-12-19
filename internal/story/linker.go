package story

import (
	"cmp"
	"context"
	"log"
	"slices"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Options configure a Linker. Store is required; zero values take the defaults.
type Options struct {
	Store      Store
	Every      time.Duration    // how often to link; 15 minutes
	Window     time.Duration    // events seen in it are linked; 48 hours
	Recent     time.Duration    // a storyline's events of that long are matched against; 7 days
	Keep       time.Duration    // storylines quiet that long are dropped; 60 days
	MinSources int              // events covered by fewer outlets are left out; 3
	Seed       int              // outlets an unlinked event needs to start a storyline; 8
	Threshold  float64          // centred cosine to join a storyline; 0.6
	MinCentre  int              // fewer active events than this: no centring; 20
	Now        func() time.Time // time.Now when nil
}

// Linker links events into storylines.
type Linker struct{ o Options }

// NewLinker makes a linker.
func NewLinker(o Options) *Linker {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.Every, 15*time.Minute)
	def(&o.Window, 2*Day)
	def(&o.Recent, 7*Day)
	def(&o.Keep, 60*Day)
	if o.MinSources <= 0 {
		o.MinSources = 3
	}
	if o.Seed <= 0 {
		o.Seed = 8
	}
	if o.Threshold <= 0 {
		o.Threshold = 0.6
	}
	if o.MinCentre <= 0 {
		o.MinCentre = 20
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Linker{o: o}
}

// Run links now, then every Every, until ctx ends.
func (l *Linker) Run(ctx context.Context) {
	t := time.NewTicker(l.o.Every)
	defer t.Stop()
	for {
		if _, err := l.Link(ctx); err != nil && ctx.Err() == nil {
			log.Printf("story: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// line is a storyline being matched: the sum of its recent centred
// centroids, and the lead places of its events.
type line struct {
	id     int64
	sum    []float64
	places map[string]bool
}

func (s *line) add(v []float32, places []string) {
	if s.places == nil {
		s.places = map[string]bool{}
	}
	for _, p := range places[:min(2, len(places))] {
		s.places[p] = true
	}
	if s.sum == nil {
		s.sum = make([]float64, len(v))
	}
	if len(v) != len(s.sum) {
		return
	}
	for i, x := range v {
		s.sum[i] += float64(x)
	}
}

// Link runs one pass and returns how many entries it saved.
func (l *Linker) Link(ctx context.Context) (int, error) {
	o := l.o
	now := o.Now()
	var evs []model.Event
	var err error
	if c, ok := o.Store.(coveredLister); ok { // only the covered events leave the database
		evs, err = c.CoveredEvents(ctx, now.Add(-o.Window), o.MinSources)
	} else {
		evs, err = o.Store.ActiveEvents(ctx, now.Add(-o.Window))
	}
	if err != nil {
		return 0, err
	}
	evs = slices.DeleteFunc(evs, func(e model.Event) bool { return e.Sources < o.MinSources || len(e.Centroid) == 0 })
	if len(evs) == 0 {
		return 0, o.Store.PruneStories(ctx, now.Add(-o.Keep))
	}
	known, err := o.Store.StoryEntries(ctx, now.Add(-o.Recent), true)
	if err != nil {
		return 0, err
	}

	// Centre on the active events: what they share is news, not a story.
	var mean []float64
	if len(evs) >= o.MinCentre {
		vs := make([][]float32, len(evs))
		for i, e := range evs {
			vs[i] = e.Centroid
		}
		mean = meanOf(vs)
	}
	byEvent := make(map[int64]Entry, len(known))
	lines := map[int64]*line{}
	for _, e := range known {
		byEvent[e.EventID] = e
		if len(e.Centroid) == 0 {
			continue
		}
		ln := lines[e.StoryID]
		if ln == nil {
			ln = &line{id: e.StoryID}
			lines[e.StoryID] = ln
		}
		ln.add(centre(e.Centroid, mean), e.Places)
	}

	// The biggest first, so clean seeds form before small events look for one.
	slices.SortStableFunc(evs, func(a, b model.Event) int {
		return cmp.Or(cmp.Compare(b.Sources, a.Sources), cmp.Compare(a.ID, b.ID))
	})
	var save []Entry
	touched := map[int64]bool{}
	for _, ev := range evs {
		en := Entry{EventID: ev.ID, Title: ev.Title, Topic: ev.Topic, FirstSeen: ev.FirstSeen, LastSeen: ev.LastSeen,
			Sources: ev.Sources, Countries: ev.Countries, Places: ev.Places, Centroid: ev.Centroid}
		if old, ok := byEvent[ev.ID]; ok {
			en.StoryID = old.StoryID
			save, touched[en.StoryID] = append(save, en), true
			continue
		}
		v := centre(ev.Centroid, mean)
		var best *line
		bestSim := o.Threshold
		for _, ln := range lines {
			if !ln.near(ev.Places) {
				continue
			}
			if sim := dot(v, normalize(ln.sum)); sim >= bestSim {
				best, bestSim = ln, sim
			}
		}
		if best == nil {
			if ev.Sources < o.Seed {
				continue
			}
			nl := Line{Title: ev.Title, Topic: ev.Topic, FirstSeen: ev.FirstSeen, LastSeen: ev.LastSeen, Events: 1, Sources: ev.Sources}
			if err := o.Store.SaveStoryline(ctx, &nl); err != nil {
				return 0, err
			}
			best = &line{id: nl.ID}
			lines[nl.ID] = best
		}
		best.add(v, ev.Places)
		en.StoryID = best.id
		byEvent[ev.ID] = en
		save, touched[en.StoryID] = append(save, en), true
	}
	if err := o.Store.SaveStoryEntries(ctx, save); err != nil {
		return 0, err
	}
	for id := range touched {
		ln, es, err := o.Store.Storyline(ctx, id)
		if err != nil {
			return 0, err
		}
		Aggregate(&ln, es)
		if err := o.Store.SaveStoryline(ctx, &ln); err != nil {
			return 0, err
		}
	}
	return len(save), o.Store.PruneStories(ctx, now.Add(-o.Keep))
}

// near tells whether an event about these places may join: it shares a lead
// place with the line, or either has none.
func (s *line) near(places []string) bool {
	if len(places) == 0 || len(s.places) == 0 {
		return true
	}
	for _, p := range places[:min(2, len(places))] {
		if s.places[p] {
			return true
		}
	}
	return false
}

// coveredLister is a store that can select by coverage in SQL, so a link
// pass reads a few thousand centroids, not every active event's.
type coveredLister interface {
	CoveredEvents(ctx context.Context, since time.Time, minSources int) ([]model.Event, error)
}
