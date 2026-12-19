package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// batchClusterer is an assignClusterer that records the size of each batch
// and the origins in the order it got them; while asleep it fails as an
// embedder whose machine sleeps.
type batchClusterer struct {
	assignClusterer
	asleep  atomic.Bool
	mu      sync.Mutex
	batches []int
	origins []string
}

func (c *batchClusterer) Add(ctx context.Context, arts []model.Article) ([]model.Event, []model.Event, error) {
	if c.asleep.Load() {
		return nil, nil, fmt.Errorf("cluster: embed: %w", embed.ErrUnavailable)
	}
	c.mu.Lock()
	c.batches = append(c.batches, len(arts))
	for _, a := range arts {
		c.origins = append(c.origins, a.Origin)
	}
	c.mu.Unlock()
	return c.assignClusterer.Add(ctx, arts)
}

// burst is a source returning n articles of an origin at once.
type burst struct {
	name, origin string
	n            int
	published    time.Time
	fetched      time.Time
	calls        atomic.Int32
}

func (b *burst) Name() string            { return b.name }
func (b *burst) Interval() time.Duration { return time.Hour }
func (b *burst) Fetch(context.Context) ([]model.Article, error) {
	k := b.calls.Add(1)
	arts := make([]model.Article, b.n)
	for i := range arts {
		arts[i] = model.Article{URL: fmt.Sprintf("https://%s.example.org/%d/%d", b.name, k, i), Title: fmt.Sprintf("%s %d %d", b.name, k, i),
			Source: b.name + ".example.org", Origin: b.origin, Published: b.published, Fetched: b.fetched}
	}
	return arts, nil
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sismo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// A fetch bigger than a batch reaches the clusterer Backlog articles at a
// time, never all at once.
func TestFetchClusteredInBatches(t *testing.T) {
	st := openStore(t)
	cl := &batchClusterer{assignClusterer: assignClusterer{st: st}}
	src := &burst{name: "g", origin: "gdelt", n: 25, published: time.Now()}
	e := New(Options{Sources: []model.Source{src}, Store: st, Clusterer: cl, Logf: t.Logf, Backlog: 10})
	e.Once(context.Background())
	if fmt.Sprint(cl.batches) != "[10 10 5]" {
		t.Fatalf("batches %v", cl.batches)
	}
	if s := e.Status(); s.Backlog != 0 || s.Embedder != "up" || s.DrainRate != 2.5 || s.HeapBytes == 0 {
		t.Fatalf("status %+v", s)
	}
}

// While the embedder sleeps, fetches store and the queue waits on disk; once
// it wakes, the queue drains in bounded batches, curated sources before
// GDELT, each drain at most DrainBudget before the fetches get a turn.
func TestQueueWaitsAndDrains(t *testing.T) {
	st := openStore(t)
	cl := &batchClusterer{assignClusterer: assignClusterer{st: st}}
	cl.asleep.Store(true)
	g := &burst{name: "g", origin: "gdelt", n: 30, published: time.Now().Add(-time.Hour)}
	r := &burst{name: "r", origin: "rss", n: 5, published: time.Now()}
	e := New(Options{Sources: []model.Source{g, r}, Store: st, Clusterer: cl, Logf: t.Logf, Backlog: 10, DrainBudget: 20})
	e.Once(context.Background())
	s := e.Status()
	if s.Backlog != 35 || s.Embedder != "unavailable" || s.ClusterError == "" || s.New != 35 {
		t.Fatalf("asleep %+v", s)
	}
	cl.asleep.Store(false)
	if !e.drain(context.Background(), st) {
		t.Fatal("a drain over budget says nothing is left")
	}
	if fmt.Sprint(cl.batches) != "[10 10]" {
		t.Fatalf("first drain batches %v", cl.batches)
	}
	for i, o := range cl.origins[:5] {
		if o != "rss" {
			t.Fatalf("origin %d is %s: curated sources come first (%v)", i, o, cl.origins)
		}
	}
	if s := e.Status(); s.Backlog != 15 || s.Embedder != "up" {
		t.Fatalf("after one drain %+v", s)
	}
	for e.drain(context.Background(), st) {
	}
	if s := e.Status(); s.Backlog != 0 || len(cl.origins) != 35 {
		t.Fatalf("drained %+v, %d clustered", s, len(cl.origins))
	}
}

// An article that waited in the queue longer than the window is stored and
// searchable but never clustered: it is skipped for good, so the queue cannot
// grow without end.
func TestOldArticlesSkipped(t *testing.T) {
	st := openStore(t)
	cl := &batchClusterer{assignClusterer: assignClusterer{st: st}}
	cl.asleep.Store(true)
	old := &burst{name: "o", origin: "rss", n: 3, published: time.Now().Add(-72 * time.Hour), fetched: time.Now().Add(-49 * time.Hour)}
	e := New(Options{Sources: []model.Source{old}, Store: st, Clusterer: cl, Logf: t.Logf})
	e.Once(context.Background())
	cl.asleep.Store(false)
	for e.drain(context.Background(), st) {
	}
	if len(cl.batches) != 0 {
		t.Fatalf("old articles clustered: %v", cl.batches)
	}
	if s := e.Status(); s.Backlog != 0 || s.Skipped != 3 || s.New != 3 {
		t.Fatalf("status %+v", s)
	}
}

// Without a clusterer (no embedding model) articles are stored, nothing is
// grouped, and the status says so.
func TestNoClusterer(t *testing.T) {
	st := openStore(t)
	src := &burst{name: "r", origin: "rss", n: 4, published: time.Now()}
	e := New(Options{Sources: []model.Source{src}, Store: st, Logf: t.Logf, Jitter: -1})
	run(t, e)
	waitFor(t, "a fetch", func() bool { return e.Status().New == 4 })
	if s := e.Status(); s.Embedder != "none" || s.Changed != 0 {
		t.Fatalf("status %+v", s)
	}
	if arts, err := st.Search(context.Background(), "r", time.Now().Add(-time.Hour), 10); err != nil || len(arts) != 4 {
		t.Fatalf("search %d, %v", len(arts), err)
	}
}
