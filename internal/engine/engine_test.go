package engine

import (
	"context"
	"errors"
	"fmt"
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

// fakeStore keeps URLs only: enough for the engine.
type fakeStore struct {
	model.Store
	mu     sync.Mutex
	seen   map[string]bool
	pruned []time.Time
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
		ev := model.Event{ID: a.ID, Title: a.Title}
		changed = append(changed, ev)
		if c.added%3 == 0 {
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
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- e.Run(ctx) }()
	waitFor(t, "three fetches each", func() bool { return a.calls.Load() >= 3 && b.calls.Load() >= 3 })
	waitFor(t, "a prune", func() bool { st.mu.Lock(); defer st.mu.Unlock(); return len(st.pruned) > 0 })
	cancel()
	<-done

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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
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

// Articles the clusterer failed on are stored, so never new again: they go
// with the next batch.
func TestClustererRetry(t *testing.T) {
	a := &fakeSource{name: "a", interval: time.Hour}
	cl := &flakyClusterer{}
	e := New(Options{Sources: []model.Source{a}, Store: &fakeStore{seen: map[string]bool{}}, Clusterer: cl, Logf: t.Logf})
	e.Once(context.Background())
	if s := e.Status().Sources[0]; s.LastError != "embedder not ready" || s.New != 2 {
		t.Fatalf("after the failure %+v", s)
	}
	e.Once(context.Background())
	// The second batch holds the two pending articles and the one new.
	if cl.added != 3 || len(cl.got) != 5 || e.Status().Sources[0].LastError != "" {
		t.Fatalf("clustered %d, got %v, status %+v", cl.added, cl.got, e.Status().Sources[0])
	}
}
