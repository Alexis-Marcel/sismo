package engine

import (
	"context"
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Clusterer groups new articles into events: it returns the events it changed
// and those of them that just started to rise.
type Clusterer interface {
	Add(ctx context.Context, arts []model.Article) (changed, risen []model.Event, err error)
}

// Options configure an Engine. Sources, Store and Clusterer are required.
type Options struct {
	Sources   []model.Source
	Store     model.Store
	Clusterer Clusterer
	// OnRisen hears the events that just started to rise, after each fetch
	// that made some rise.
	OnRisen func([]model.Event)
	// Retention is how long news is kept: 14 days when zero.
	Retention time.Duration
	// PruneEvery is how often old news is dropped: an hour when zero.
	PruneEvery time.Duration
	// Jitter is the largest random delay before a source's first fetch, so
	// they do not all start at once: 5 seconds when zero, none when negative.
	Jitter time.Duration
	// RetryMin is the first delay after a failed fetch, doubled at each
	// failure in a row and capped at the source's interval: 30s when zero.
	RetryMin time.Duration
	// Logf logs one line per fetch: log.Printf when nil.
	Logf func(format string, args ...any)
}

// Engine runs the sources. Its methods are safe for concurrent use.
type Engine struct {
	o      Options
	ingest sync.Mutex // one batch at a time reaches the store and the clusterer
	// pending are stored articles the clusterer failed on: they go with the
	// next batch, since the store will not give them as new again.
	pending []model.Article

	mu     sync.Mutex
	status map[string]*SourceStatus
	pruned time.Time
}

// SourceStatus is what a source did lately.
type SourceStatus struct {
	Name      string        `json:"name"`
	Interval  time.Duration `json:"-"`
	Every     string        `json:"every"`
	LastFetch time.Time     `json:"last_fetch,omitzero"`
	LastOK    time.Time     `json:"last_ok,omitzero"`
	LastError string        `json:"last_error,omitempty"`
	Failures  int           `json:"failures,omitempty"` // in a row
	Fetches   int           `json:"fetches"`
	Fetched   int           `json:"fetched"` // articles read, duplicates included
	New       int           `json:"new"`     // articles stored
	Changed   int           `json:"events_changed"`
	Risen     int           `json:"events_risen"`
}

// Status is the engine's state, for a status tool.
type Status struct {
	Sources []SourceStatus `json:"sources"`
	Fetched int            `json:"fetched"`
	New     int            `json:"new"`
	Changed int            `json:"events_changed"`
	Risen   int            `json:"events_risen"`
	Pruned  time.Time      `json:"last_prune,omitzero"`
}

// New makes an engine; Run starts it.
func New(o Options) *Engine {
	if o.Retention <= 0 {
		o.Retention = 14 * 24 * time.Hour
	}
	if o.PruneEvery <= 0 {
		o.PruneEvery = time.Hour
	}
	if o.Jitter == 0 {
		o.Jitter = 5 * time.Second
	}
	if o.RetryMin <= 0 {
		o.RetryMin = 30 * time.Second
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	e := &Engine{o: o, status: map[string]*SourceStatus{}}
	for _, s := range o.Sources {
		e.status[s.Name()] = &SourceStatus{Name: s.Name(), Interval: s.Interval(), Every: s.Interval().String()}
	}
	return e
}

// Run fetches every source on its interval and prunes old news until ctx ends.
func (e *Engine) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for _, s := range e.o.Sources {
		wg.Go(func() { e.loop(ctx, s) })
	}
	wg.Go(func() { e.pruneLoop(ctx) })
	if r, ok := e.o.Clusterer.(Refresher); ok {
		wg.Go(func() { e.refreshLoop(ctx, r) })
	}
	wg.Wait()
	return ctx.Err()
}

// Once fetches every source once, in parallel, and returns when all are done.
// A source's error is logged and counted, not returned.
func (e *Engine) Once(ctx context.Context) {
	var wg sync.WaitGroup
	for _, s := range e.o.Sources {
		wg.Go(func() { e.fetch(ctx, s) })
	}
	wg.Wait()
}

func (e *Engine) loop(ctx context.Context, s model.Source) {
	wait := time.Duration(0)
	if e.o.Jitter > 0 {
		wait = rand.N(e.o.Jitter)
	}
	failures := 0
	for {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if e.fetch(ctx, s) {
			failures = 0
			wait = s.Interval()
			continue
		}
		if ctx.Err() != nil {
			return
		}
		failures++
		wait = min(e.o.RetryMin<<min(failures-1, 16), s.Interval())
	}
}

// fetch reads a source once and ingests what is new; false when it failed.
func (e *Engine) fetch(ctx context.Context, s model.Source) bool {
	start := time.Now()
	arts, err := s.Fetch(ctx)
	var fresh []model.Article
	var changed, risen []model.Event
	if err == nil {
		fresh, changed, risen, err = e.ingestArticles(ctx, arts)
	}
	took := time.Since(start).Round(time.Millisecond)

	e.mu.Lock()
	st := e.status[s.Name()]
	if st == nil {
		st = &SourceStatus{Name: s.Name(), Interval: s.Interval(), Every: s.Interval().String()}
		e.status[s.Name()] = st
	}
	st.LastFetch = start
	st.Fetches++
	st.Fetched += len(arts)
	st.New += len(fresh)
	st.Changed += len(changed)
	st.Risen += len(risen)
	if err != nil {
		st.LastError = err.Error()
		st.Failures++
	} else {
		st.LastOK = start
		st.LastError = ""
		st.Failures = 0
	}
	e.mu.Unlock()

	if err != nil {
		e.o.Logf("fetch source=%s fetched=%d new=%d error=%q took=%s", s.Name(), len(arts), len(fresh), err.Error(), took)
	} else {
		e.o.Logf("fetch source=%s fetched=%d new=%d events_changed=%d risen=%d took=%s", s.Name(), len(arts), len(fresh), len(changed), len(risen), took)
	}
	if len(risen) > 0 && e.o.OnRisen != nil {
		e.o.OnRisen(risen)
	}
	return err == nil
}

// maxPending caps the articles kept for the clusterer while it fails.
const maxPending = 5000

func (e *Engine) ingestArticles(ctx context.Context, arts []model.Article) (fresh []model.Article, changed, risen []model.Event, err error) {
	e.ingest.Lock()
	defer e.ingest.Unlock()
	if len(arts) > 0 {
		fresh, err = e.o.Store.AddArticles(ctx, arts)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	batch := append(e.pending, fresh...)
	if len(batch) == 0 {
		return fresh, nil, nil, nil
	}
	changed, risen, err = e.o.Clusterer.Add(ctx, batch)
	if err != nil {
		if len(batch) > maxPending {
			e.o.Logf("cluster: dropping %d articles left unclustered", len(batch)-maxPending)
			batch = batch[len(batch)-maxPending:]
		}
		e.pending = batch
		return fresh, nil, nil, err
	}
	e.pending = nil
	return fresh, changed, risen, nil
}

// Refresher is a Clusterer whose scores decay with time: Refresh rescores the
// active events and saves those that moved.
type Refresher interface {
	Refresh(ctx context.Context) ([]model.Event, error)
}

// refreshLoop rescores the active events every few minutes, so a story that
// stopped being covered sinks even when nothing new arrives.
func (e *Engine) refreshLoop(ctx context.Context, r Refresher) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.ingest.Lock()
			_, err := r.Refresh(ctx)
			e.ingest.Unlock()
			if err != nil {
				e.o.Logf("refresh error=%q", err.Error())
			}
		}
	}
}

func (e *Engine) pruneLoop(ctx context.Context) {
	t := time.NewTicker(e.o.PruneEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Prune(ctx)
		}
	}
}

// Prune drops the news older than the retention.
func (e *Engine) Prune(ctx context.Context) {
	now := time.Now()
	e.ingest.Lock()
	err := e.o.Store.Prune(ctx, now.Add(-e.o.Retention))
	e.ingest.Unlock()
	if err != nil {
		e.o.Logf("prune error=%q", err.Error())
		return
	}
	e.mu.Lock()
	e.pruned = now
	e.mu.Unlock()
}

// Status says what each source did lately, and the totals.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := Status{Sources: []SourceStatus{}, Pruned: e.pruned}
	for _, s := range e.status {
		out.Sources = append(out.Sources, *s)
		out.Fetched += s.Fetched
		out.New += s.New
		out.Changed += s.Changed
		out.Risen += s.Risen
	}
	slices.SortFunc(out.Sources, func(a, b SourceStatus) int { return strings.Compare(a.Name, b.Name) })
	return out
}
