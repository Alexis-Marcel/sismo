package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// fakeSource returns new articles at each fetch, or fails while failing is set.
type fakeSource struct {
	name     string
	interval time.Duration
	calls    atomic.Int32
	failing  atomic.Bool
}

func (s *fakeSource) Name() string            { return s.name }
func (s *fakeSource) Interval() time.Duration { return s.interval }
func (s *fakeSource) Fetch(context.Context) ([]model.Article, error) {
	n := s.calls.Add(1)
	if s.failing.Load() {
		return nil, errors.New("feed down")
	}
	return []model.Article{
		{URL: fmt.Sprintf("https://%s.example.org/%d", s.name, n), Title: "story"},
		{URL: fmt.Sprintf("https://%s.example.org/same", s.name), Title: "always the same"},
	}, nil
}

// fakeStore keeps URLs only: enough for the engine. It holds an event unless
// empty is set, and records the events saved.
type fakeStore struct {
	model.Store
	mu     sync.Mutex
	seen   map[string]bool
	pruned []time.Time
	empty  bool
	saved  []model.Event
}

func (s *fakeStore) Events(context.Context, model.EventQuery) ([]model.Event, error) {
	if s.empty {
		return nil, nil
	}
	return []model.Event{{ID: 1}}, nil
}

func (s *fakeStore) SaveEvent(_ context.Context, e *model.Event) error {
	s.mu.Lock()
	s.saved = append(s.saved, *e)
	s.mu.Unlock()
	return nil
}

func (s *fakeStore) AddArticles(_ context.Context, arts []model.Article) ([]model.Article, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var fresh []model.Article
	for _, a := range arts {
		if !s.seen[a.URL] {
			s.seen[a.URL] = true
			a.ID = int64(len(s.seen))
			fresh = append(fresh, a)
		}
	}
	return fresh, nil
}

func (s *fakeStore) Prune(_ context.Context, before time.Time) error {
	s.mu.Lock()
	s.pruned = append(s.pruned, before)
	s.mu.Unlock()
	return nil
}

// fakeClusterer makes one event per article and says every third one rises.
type fakeClusterer struct {
	mu    sync.Mutex
	added int
}

func (c *fakeClusterer) Add(_ context.Context, arts []model.Article) (changed, risen []model.Event, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range arts {
		c.added++
		ev := model.Event{ID: a.ID, Title: a.Title, Rising: c.added%3 == 0}
		changed = append(changed, ev)
		if ev.Rising {
			risen = append(risen, ev)
		}
	}
	return changed, risen, nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Each source runs on its interval; new articles reach the clusterer, the
// risen events the callback, and the status counts them all.
// run starts e.Run and returns what stops it and waits for its end; the
// test's cleanup stops it too, so no goroutine logs after the test returns.
func run(t *testing.T, e *Engine) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	stop = sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return stop
}

func TestRun(t *testing.T) {
	a := &fakeSource{name: "a", interval: 20 * time.Millisecond}
	b := &fakeSource{name: "b", interval: 30 * time.Millisecond}
	st := &fakeStore{seen: map[string]bool{}}
	cl := &fakeClusterer{}
	var risen atomic.Int32
	e := New(Options{
		Sources: []model.Source{a, b}, Store: st, Clusterer: cl,
		OnRisen:    func(evs []model.Event) { risen.Add(int32(len(evs))) },
		PruneEvery: 25 * time.Millisecond, Retention: time.Hour, Jitter: -1,
		Logf: t.Logf,
	})
	stop := run(t, e)
	waitFor(t, "three fetches each", func() bool { return a.calls.Load() >= 3 && b.calls.Load() >= 3 })
	waitFor(t, "a prune", func() bool { st.mu.Lock(); defer st.mu.Unlock(); return len(st.pruned) > 0 })
	stop()

	s := e.Status()
	if len(s.Sources) != 2 || s.Sources[0].Name != "a" || s.Sources[1].Name != "b" {
		t.Fatalf("sources %+v", s.Sources)
	}
	// The same URL comes back at each fetch: only the first one is new.
	for _, src := range s.Sources {
		if src.Fetched != 2*src.Fetches || src.New != src.Fetches+1 || src.LastOK.IsZero() || src.LastError != "" {
			t.Fatalf("source %+v", src)
		}
	}
	if s.New != cl.added || s.Changed != cl.added || s.Risen != int(risen.Load()) || s.Risen == 0 {
		t.Fatalf("status %+v, clustered %d, risen %d", s, cl.added, risen.Load())
	}
	if s.Pruned.IsZero() {
		t.Fatal("no prune in the status")
	}
	st.mu.Lock()
	if d := time.Since(st.pruned[0]); d < time.Hour || d > time.Hour+time.Minute {
		t.Fatalf("pruned before %s", d)
	}
	st.mu.Unlock()
}

// A failing source is retried sooner and sooner after its interval, never
// stops the others, and recovers when it comes back.
func TestFailingSource(t *testing.T) {
	bad := &fakeSource{name: "bad", interval: time.Hour}
	bad.failing.Store(true)
	good := &fakeSource{name: "good", interval: 10 * time.Millisecond}
	e := New(Options{
		Sources: []model.Source{bad, good}, Store: &fakeStore{seen: map[string]bool{}}, Clusterer: &fakeClusterer{},
		RetryMin: 5 * time.Millisecond, Jitter: -1, Logf: t.Logf,
	})
	run(t, e)
	waitFor(t, "retries", func() bool { return bad.calls.Load() >= 3 })
	s := e.Status()
	if s.Sources[0].LastError != "feed down" || s.Sources[0].Failures < 2 || !s.Sources[0].LastOK.IsZero() {
		t.Fatalf("bad %+v", s.Sources[0])
	}
	bad.failing.Store(false)
	waitFor(t, "recovery", func() bool { return e.Status().Sources[0].LastError == "" })
	if s := e.Status().Sources[0]; s.Failures != 0 || s.New == 0 {
		t.Fatalf("bad after recovery %+v", s)
	}
	if good.calls.Load() < 3 {
		t.Fatalf("good fetched %d times", good.calls.Load())
	}
}

// Once fetches each source once.
func TestOnce(t *testing.T) {
	a := &fakeSource{name: "a", interval: time.Hour}
	cl := &fakeClusterer{}
	e := New(Options{Sources: []model.Source{a}, Store: &fakeStore{seen: map[string]bool{}}, Clusterer: cl, Logf: t.Logf})
	e.Once(context.Background())
	if a.calls.Load() != 1 || cl.added != 2 {
		t.Fatalf("calls %d, clustered %d", a.calls.Load(), cl.added)
	}
}

// flakyClusterer fails its first call.
type flakyClusterer struct {
	fakeClusterer
	failed bool
	got    []string
}

func (c *flakyClusterer) Add(ctx context.Context, arts []model.Article) ([]model.Event, []model.Event, error) {
	for _, a := range arts {
		c.got = append(c.got, a.URL)
	}
	if !c.failed {
		c.failed = true
		return nil, nil, errors.New("embedder not ready")
	}
	return c.fakeClusterer.Add(ctx, arts)
}

// Without a store that keeps a backlog, the articles the clusterer fails on
// are stored and not clustered; the fetch itself succeeds, and the status
// says the clusterer fails until it works again.
func TestClustererFailure(t *testing.T) {
	a := &fakeSource{name: "a", interval: time.Hour}
	cl := &flakyClusterer{}
	e := New(Options{Sources: []model.Source{a}, Store: &fakeStore{seen: map[string]bool{}}, Clusterer: cl, Logf: t.Logf})
	e.Once(context.Background())
	if s := e.Status(); s.Sources[0].LastError != "" || s.New != 2 || s.ClusterError != "embedder not ready" || s.ClusterDown.IsZero() || s.Backlog != 2 {
		t.Fatalf("after the failure %+v", s)
	}
	e.Once(context.Background())
	if s := e.Status(); cl.added != 1 || s.ClusterError != "" || !s.ClusterDown.IsZero() {
		t.Fatalf("clustered %d, status %+v", cl.added, s)
	}
}

// A source's first fetch after a start is quiet: what it brings is a backlog
// new to us, not a story growing now. Nothing is reported rising; the stored
// flags stay (the store is not empty: they may be right). The next fetch
// reports.
func TestFirstFetchQuiet(t *testing.T) {
	a := &fakeSource{name: "a", interval: time.Hour}
	st := &fakeStore{seen: map[string]bool{}}
	cl := &fakeClusterer{added: 2} // the first article rises
	var risen atomic.Int32
	e := New(Options{Sources: []model.Source{a}, Store: st, Clusterer: cl,
		OnRisen: func(evs []model.Event) { risen.Add(int32(len(evs))) }, Logf: t.Logf})
	e.Once(context.Background())
	if risen.Load() != 0 || e.Status().Risen != 0 || len(st.saved) != 0 {
		t.Fatalf("risen %d, saved %+v, status %+v", risen.Load(), st.saved, e.Status())
	}
	cl.added = 2
	e.Once(context.Background())
	if risen.Load() != 1 || e.Status().Risen != 1 {
		t.Fatalf("second fetch: risen %d", risen.Load())
	}
}

// stickyClusterer puts every article in event 7, rising from the start, and
// reports it risen once, as the real clusterer does.
type stickyClusterer struct{ told bool }

func (c *stickyClusterer) Add(context.Context, []model.Article) (changed, risen []model.Event, err error) {
	ev := model.Event{ID: 7, Rising: true}
	if !c.told {
		c.told = true
		risen = []model.Event{ev}
	}
	return []model.Event{ev}, risen, nil
}

// An event muted while quiet is reported when it still rises after; a first
// fetch that fails keeps the next one quiet.
func TestMutedReportedLater(t *testing.T) {
	a := &fakeSource{name: "a", interval: time.Hour}
	a.failing.Store(true)
	var got []int64
	e := New(Options{Sources: []model.Source{a}, Store: &fakeStore{seen: map[string]bool{}},
		Clusterer: &stickyClusterer{}, Logf: t.Logf,
		OnRisen: func(evs []model.Event) {
			for _, ev := range evs {
				got = append(got, ev.ID)
			}
		}})
	e.Once(context.Background()) // fails
	a.failing.Store(false)
	e.Once(context.Background()) // first success: quiet
	if len(got) != 0 {
		t.Fatalf("reported while quiet: %v", got)
	}
	e.Once(context.Background()) // still rising: reported once
	e.Once(context.Background())
	if !slices.Equal(got, []int64{7}) {
		t.Fatalf("reported %v", got)
	}
}

// On an empty store, nothing rises during ColdQuiet, whatever the fetch, and
// the rising flags the clusterer stored are cleared.
func TestColdStartQuiet(t *testing.T) {
	for _, quiet := range []time.Duration{time.Hour, -1} {
		a := &fakeSource{name: "a", interval: time.Hour}
		st := &fakeStore{seen: map[string]bool{}, empty: true}
		var risen atomic.Int32
		e := New(Options{Sources: []model.Source{a}, Store: st, Clusterer: &fakeClusterer{},
			OnRisen:   func(evs []model.Event) { risen.Add(int32(len(evs))) },
			ColdQuiet: quiet, Logf: t.Logf})
		for range 4 {
			e.Once(context.Background())
		}
		if quiet > 0 && risen.Load() != 0 || quiet < 0 && risen.Load() == 0 {
			t.Fatalf("quiet %s: risen %d", quiet, risen.Load())
		}
		calmed := len(st.saved) > 0 && !slices.ContainsFunc(st.saved, func(e model.Event) bool { return e.Rising })
		if calmed != (quiet > 0) {
			t.Fatalf("quiet %s: saved %+v", quiet, st.saved)
		}
	}
}

// statefulSource counts its fetches in its state.
type statefulSource struct {
	fakeSource
	cursor int
}

func (s *statefulSource) Fetch(ctx context.Context) ([]model.Article, error) {
	s.cursor++
	return s.fakeSource.Fetch(ctx)
}
func (s *statefulSource) State() []byte { return fmt.Appendf(nil, `{"cursor":%d}`, s.cursor) }
func (s *statefulSource) Restore(b []byte) error {
	var v struct{ Cursor int }
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	s.cursor = v.Cursor
	return nil
}

// A stateful source's state is saved after each fetch and given back at the
// next start; the others are left alone.
func TestState(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sismo.state.json")
	run := func(empty ...bool) *statefulSource {
		s := &statefulSource{fakeSource: fakeSource{name: "s", interval: time.Hour}}
		plain := &fakeSource{name: "plain", interval: time.Hour}
		e := New(Options{Sources: []model.Source{s, plain}, Store: &fakeStore{seen: map[string]bool{}, empty: len(empty) > 0},
			Clusterer: &fakeClusterer{}, StateFile: file, Logf: t.Logf})
		e.Once(context.Background())
		e.Once(context.Background())
		return s
	}
	if s := run(); s.cursor != 2 {
		t.Fatalf("first run cursor %d", s.cursor)
	}
	if s := run(); s.cursor != 4 {
		t.Fatalf("second run cursor %d", s.cursor)
	}
	data, _ := os.ReadFile(file)
	if !strings.Contains(string(data), `"cursor": 4`) || strings.Contains(string(data), "plain") {
		t.Fatalf("state file %s", data)
	}
	// An empty store (a deleted database) ignores the state: what it says was
	// read is lost.
	if s := run(true); s.cursor != 2 {
		t.Fatalf("empty store cursor %d", s.cursor)
	}
	os.WriteFile(file, []byte("not json"), 0o644) // a broken file: start afresh
	if s := run(); s.cursor != 2 {
		t.Fatalf("after a broken file cursor %d", s.cursor)
	}
}

// A restart within a cold start's quiet hours stays quiet: the stories are
// still only new to us.
func TestColdQuietSurvivesRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sismo.state.json")
	var risen atomic.Int32
	run := func(empty bool) {
		s := &statefulSource{fakeSource: fakeSource{name: "s", interval: time.Hour}}
		e := New(Options{Sources: []model.Source{s}, Store: &fakeStore{seen: map[string]bool{}, empty: empty},
			Clusterer: &fakeClusterer{}, StateFile: file, ColdQuiet: time.Hour, Logf: t.Logf,
			OnRisen: func(evs []model.Event) { risen.Add(int32(len(evs))) }})
		for range 4 {
			e.Once(context.Background())
		}
	}
	run(true)
	run(false)
	if risen.Load() != 0 {
		t.Fatalf("risen %d after a restart within the quiet hours", risen.Load())
	}
}

type batchKey struct{}

// batchStore is a store that can batch: it marks the batch's context.
type batchStore struct {
	*fakeStore
	batches int
}

func (s *batchStore) Batch(ctx context.Context, fn func(context.Context) error) error {
	s.batches++
	return fn(context.WithValue(ctx, batchKey{}, true))
}

// ctxClusterer records whether Add ran inside a batch.
type ctxClusterer struct {
	fakeClusterer
	inBatch bool
}

func (c *ctxClusterer) Add(ctx context.Context, arts []model.Article) ([]model.Event, []model.Event, error) {
	c.inBatch = ctx.Value(batchKey{}) != nil
	return c.fakeClusterer.Add(ctx, arts)
}

// A store that batches gets the clusterer's writes in one batch.
func TestClustererWritesBatched(t *testing.T) {
	st := &batchStore{fakeStore: &fakeStore{seen: map[string]bool{}}}
	cl := &ctxClusterer{}
	e := New(Options{Sources: []model.Source{&fakeSource{name: "a", interval: time.Hour}}, Store: st, Clusterer: cl, Logf: t.Logf})
	e.Once(context.Background())
	if st.batches != 1 || !cl.inBatch {
		t.Fatalf("batches %d, clusterer in batch %v", st.batches, cl.inBatch)
	}
}
