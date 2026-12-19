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

// Options configure an Engine. Sources and Store are required. Without a
// Clusterer (no embedding model) articles are stored and searchable but not
// grouped into events.
type Options struct {
	Sources   []model.Source
	Store     model.Store
	Clusterer Clusterer
	// OnRisen hears the events that just started to rise, after each fetch
	// that made some rise.
	OnRisen func([]model.Event)
	// OnChanged hears every event the clusterer changed, once its writes are
	// committed (outside the store's batch, so it may write to the store).
	OnChanged func(context.Context, []model.Event)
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
	// ColdQuiet is how long nothing is reported rising after a start on an
	// empty store: every story looks new then, since we only just started to
	// watch it. 2 hours when zero (the clusterer calls an event younger than
	// two hours new), none when negative. Each source's first fetch after a
	// start is quiet too.
	ColdQuiet time.Duration
	// StateFile, when set, is where the sources that implement Stateful keep
	// their state between runs (a JSON file next to the database), so a
	// restart does not read everything again.
	StateFile string
	// Backlog is how many articles are clustered at a time, from a fetch or
	// from the queue (see Queuer): 500 when zero.
	Backlog int
	// BacklogEvery is how often the queue is drained: a minute when zero.
	BacklogEvery time.Duration
	// DrainBudget is how many queued articles one drain clusters at most
	// before it lets the fetches in again: 10 batches when zero.
	DrainBudget int
	// Window is how old an article may be and still be clustered: one
	// published earlier is skipped for good. 48 hours when zero (the
	// clusterer's window).
	Window time.Duration
}

// Stateful is a source that can save what it has read so far (a cursor, the
// validators of conditional GET, the ids seen) and resume from it. State
// returns JSON; Restore takes what State returned in an earlier run.
type Stateful interface {
	State() []byte
	Restore([]byte) error
}

// Engine runs the sources. Its methods are safe for concurrent use.
type Engine struct {
	o      Options
	ingest sync.Mutex // one batch at a time reaches the store and the clusterer

	mu     sync.Mutex
	status map[string]*SourceStatus
	pruned time.Time
	// The clusterer's state: its last error and since when it fails, and
	// the articles waiting for it.
	clusterErr   error
	clusterSince time.Time
	backlog      int
	skipped      int
	clustered    []drained // what was clustered lately, for the drain rate

	startOnce sync.Once
	quietTill time.Time       // nothing rises before then (cold start)
	warm      map[string]bool // sources past their first successful fetch
	// muted are the events that rose while quiet: reported when they still
	// rise after it. Guarded by ingest.
	muted  map[int64]bool
	saveMu sync.Mutex // one write of the state file at a time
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
	// Backlog is the queue: the articles stored but in no event yet,
	// published inside the window, waiting for the clusterer (its embedder
	// may be down or asleep).
	Backlog int `json:"backlog"`
	// Skipped is the articles in no event published before the window:
	// never clustered, dropped with the retention.
	Skipped int `json:"skipped,omitempty"`
	// DrainRate is how many articles were clustered a minute, over the last
	// ten minutes.
	DrainRate float64 `json:"drain_per_min"`
	// Embedder is the clusterer's state: "none" (no embedding model: stories
	// are not grouped), "up", "unavailable" (its server is down or asleep:
	// the queue waits) or "failing" (another error).
	Embedder string `json:"embedder"`
	// ClusterError is the clusterer's last error while it fails (an
	// embedder down, say), since ClusterDown; empty when it works.
	ClusterError string    `json:"cluster_error,omitempty"`
	ClusterDown  time.Time `json:"cluster_down_since,omitzero"`
	// HeapBytes is the Go heap in use (runtime/metrics).
	HeapBytes uint64 `json:"heap_bytes"`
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
	if o.ColdQuiet == 0 {
		o.ColdQuiet = 2 * time.Hour
	}
	if o.Backlog <= 0 {
		o.Backlog = 500
	}
	if o.BacklogEvery <= 0 {
		o.BacklogEvery = time.Minute
	}
	if o.DrainBudget <= 0 {
		o.DrainBudget = 10 * o.Backlog
	}
	if o.Window <= 0 {
		o.Window = 48 * time.Hour
	}
	e := &Engine{o: o, status: map[string]*SourceStatus{}, warm: map[string]bool{}, muted: map[int64]bool{}}
	for _, s := range o.Sources {
		e.status[s.Name()] = &SourceStatus{Name: s.Name(), Interval: s.Interval(), Every: s.Interval().String()}
	}
	return e
}

// Run fetches every source on its interval and prunes old news until ctx ends.
func (e *Engine) Run(ctx context.Context) error {
	e.start(ctx)
	var wg sync.WaitGroup
	for _, s := range e.o.Sources {
		wg.Go(func() { e.loop(ctx, s) })
	}
	wg.Go(func() { e.pruneLoop(ctx) })
	if q, ok := e.o.Store.(Queuer); ok && e.o.Clusterer != nil {
		wg.Go(func() { e.backlogLoop(ctx, q) })
	}
	if r, ok := e.o.Clusterer.(Refresher); ok {
		wg.Go(func() { e.refreshLoop(ctx, r) })
	}
	wg.Wait()
	return ctx.Err()
}

// Once fetches every source once, in parallel, and returns when all are done.
// A source's error is logged and counted, not returned. Then it clusters the
// whole queue, if any, in bounded batches, until it is empty or the clusterer
// fails.
func (e *Engine) Once(ctx context.Context) {
	e.start(ctx)
	var wg sync.WaitGroup
	for _, s := range e.o.Sources {
		wg.Go(func() { e.fetch(ctx, s) })
	}
	wg.Wait()
	if q, ok := e.o.Store.(Queuer); ok && e.o.Clusterer != nil {
		for e.drain(ctx, q) {
		}
	}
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
	quiet := e.quiet(s.Name(), start)
	if err == nil {
		fresh, changed, risen, err = e.ingestArticles(ctx, arts, quiet)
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
	if err == nil {
		e.warm[s.Name()] = true
	}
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
		e.o.Logf("fetch source=%s fetched=%d new=%d events_changed=%d risen=%d quiet=%t took=%s", s.Name(), len(arts), len(fresh), len(changed), len(risen), quiet, took)
	}
	if len(risen) > 0 && e.o.OnRisen != nil {
		e.o.OnRisen(risen)
	}
	if err == nil {
		e.saveState(s)
	}
	return err == nil
}

// ingestArticles stores the articles and clusters the new ones, Backlog at a
// time, unless the clusterer is failing: then they wait in the queue, and the
// drain probes it. Only a store error fails it: articles the clusterer fails
// on are stored, in no event, and wait in the queue for the next drain.
func (e *Engine) ingestArticles(ctx context.Context, arts []model.Article, quiet bool) (fresh []model.Article, changed, risen []model.Event, err error) {
	e.ingest.Lock()
	defer e.ingest.Unlock()
	if len(arts) == 0 {
		return nil, nil, nil, nil
	}
	if fresh, err = e.o.Store.AddArticles(ctx, arts); err != nil || len(fresh) == 0 {
		return fresh, nil, nil, err
	}
	if e.o.Clusterer == nil {
		return fresh, nil, nil, nil
	}
	e.mu.Lock()
	failing := e.clusterErr != nil
	e.mu.Unlock()
	todo := fresh
	if _, queued := e.o.Store.(Queuer); failing && queued { // the drain probes the clusterer
		todo = nil
	}
	since := time.Now().Add(-e.o.Window)
	todo = slices.DeleteFunc(slices.Clone(todo), func(a model.Article) bool { return !a.Published.IsZero() && a.Published.Before(since) })
	waiting := len(fresh) - len(todo)
	for len(todo) > 0 {
		n := min(len(todo), e.o.Backlog)
		c, r, cerr := e.cluster(ctx, todo[:n], quiet)
		if cerr != nil {
			waiting += len(todo)
			break
		}
		changed, risen = append(changed, c...), append(risen, r...)
		todo = todo[n:]
	}
	if waiting > 0 {
		e.mu.Lock()
		e.backlog += waiting
		e.mu.Unlock()
	}
	return fresh, changed, risen, nil
}

// cluster gives stored articles to the clusterer in one store transaction and
// records how it went. Called with the ingest lock held.
func (e *Engine) cluster(ctx context.Context, arts []model.Article, quiet bool) (changed, risen []model.Event, err error) {
	err = e.batch(ctx, func(ctx context.Context) error {
		if changed, risen, err = e.o.Clusterer.Add(ctx, arts); err != nil {
			return err
		}
		risen = e.hush(ctx, quiet, changed, risen)
		return nil
	})
	if err != nil && ctx.Err() != nil {
		return nil, nil, err // stopping, not failing
	}
	e.mu.Lock()
	switch {
	case err != nil && e.clusterErr == nil:
		e.clusterErr, e.clusterSince = err, time.Now()
		e.mu.Unlock()
		e.o.Logf("cluster: articles wait in the queue, error=%q", err.Error())
	case err != nil:
		e.clusterErr = err
		e.mu.Unlock()
	case e.clusterErr != nil:
		down := time.Since(e.clusterSince).Round(time.Second)
		e.clusterErr, e.clusterSince = nil, time.Time{}
		e.noteClustered(len(arts))
		e.mu.Unlock()
		e.o.Logf("cluster: works again after %s", down)
	default:
		e.noteClustered(len(arts))
		e.mu.Unlock()
	}
	if err != nil {
		return nil, nil, err
	}
	if e.o.OnChanged != nil && len(changed) > 0 {
		e.o.OnChanged(ctx, changed)
	}
	return changed, risen, nil
}

// Batcher is a Store that can group writes: Batch runs fn with a context whose
// writes share one transaction (the SQLite store's).
type Batcher interface {
	Batch(ctx context.Context, fn func(context.Context) error) error
}

// batch runs fn in one store transaction when the store can batch writes.
func (e *Engine) batch(ctx context.Context, fn func(context.Context) error) error {
	if b, ok := e.o.Store.(Batcher); ok {
		return b.Batch(ctx, fn)
	}
	return fn(ctx)
}

// hush decides which of the events the clusterer changed are reported as
// risen. While quiet none is: those rising are muted, and during a cold
// start's quiet hours their stored rising flag is cleared too. Once quiet is
// over, a muted event still rising is reported, since the clusterer will not
// report it again. Called with the ingest lock held.
func (e *Engine) hush(ctx context.Context, quiet bool, changed, risen []model.Event) []model.Event {
	if quiet {
		for _, ev := range changed {
			if ev.Rising {
				e.muted[ev.ID] = true
			}
		}
		if time.Now().Before(e.quietTill) {
			e.calm(ctx, changed)
		}
		return nil
	}
	if len(e.muted) == 0 {
		return risen
	}
	for _, ev := range changed {
		if !e.muted[ev.ID] {
			continue
		}
		delete(e.muted, ev.ID)
		if ev.Rising && !slices.ContainsFunc(risen, func(r model.Event) bool { return r.ID == ev.ID }) {
			risen = append(risen, ev)
		}
	}
	return risen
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
			evs, err := r.Refresh(ctx)
			risen := e.hush(ctx, time.Now().Before(e.quietTill), evs, nil)
			e.ingest.Unlock()
			if err != nil {
				e.o.Logf("refresh error=%q", err.Error())
			}
			if len(risen) > 0 && e.o.OnRisen != nil {
				e.o.OnRisen(risen)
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
	out := Status{Sources: []SourceStatus{}, Pruned: e.pruned, Backlog: e.backlog, Skipped: e.skipped,
		ClusterDown: e.clusterSince, Embedder: e.embedderState(), DrainRate: e.drainRate(time.Now()), HeapBytes: heapBytes()}
	if e.clusterErr != nil {
		out.ClusterError = e.clusterErr.Error()
	}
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

// start runs once, before the first fetch. On an empty store it keeps the
// first hours quiet and ignores the sources' saved state (it would make them
// skip what the store lost); else it restores that state.
func (e *Engine) start(ctx context.Context) {
	e.startOnce.Do(func() {
		if e.o.Clusterer == nil {
			e.restoreState() // no events ever: an empty store says nothing
			return
		}
		evs, err := e.o.Store.Events(ctx, model.EventQuery{Since: time.Now().Add(-e.o.Retention), Limit: 1})
		if err != nil {
			e.o.Logf("cold start check error=%q", err.Error())
		}
		if err != nil || len(evs) > 0 {
			e.restoreState()
			return
		}
		if e.o.ColdQuiet > 0 {
			e.quietTill = time.Now().Add(e.o.ColdQuiet)
			e.o.Logf("empty store: nothing reported rising until %s", e.quietTill.Format(time.TimeOnly))
		}
	})
}

// quiet says whether a fetch of the source starting at now may not report
// rising events: until the source's first successful fetch after a start,
// whose articles are a backlog seen for the first time, and during a cold
// start's first hours.
func (e *Engine) quiet(name string, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.warm[name] || now.Before(e.quietTill)
}

// calm clears the rising flag the clusterer stored on events during a cold
// start: a story we just started to watch is not rising, it is only new to
// us. Called with the ingest lock held, right after the clusterer saved them.
func (e *Engine) calm(ctx context.Context, evs []model.Event) {
	n := 0
	for _, ev := range evs {
		if !ev.Rising {
			continue
		}
		ev.Rising = false
		if err := e.o.Store.SaveEvent(ctx, &ev); err != nil {
			e.o.Logf("quiet: save event %d error=%q", ev.ID, err.Error())
			continue
		}
		n++
	}
	if n > 0 {
		e.o.Logf("quiet: %d events not marked rising (cold start)", n)
	}
}
