package engine

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// assignClusterer puts every article in one new event of its own, through
// the store, and fails while down is set, as one whose embedder sleeps does.
type assignClusterer struct {
	st    *store.Store
	down  atomic.Bool
	added atomic.Int32
}

func (c *assignClusterer) Add(ctx context.Context, arts []model.Article) (changed, risen []model.Event, err error) {
	if c.down.Load() {
		return nil, nil, errors.New("embed: server unavailable")
	}
	for _, a := range arts {
		ev := model.Event{Title: a.Title, FirstSeen: a.Published, LastSeen: a.Published}
		if err := c.st.SaveEvent(ctx, &ev); err != nil {
			return nil, nil, err
		}
		if err := c.st.Assign(ctx, a.ID, ev.ID); err != nil {
			return nil, nil, err
		}
		c.added.Add(1)
		changed = append(changed, ev)
	}
	return changed, nil, nil
}

// While the embedder is down, fetches keep storing; the articles wait in the
// database, survive a restart, and are clustered once it is back, a few at a
// time and oldest first.
func TestBacklogSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sismo.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a := &fakeSource{name: "a", interval: time.Hour}
	cl := &assignClusterer{st: st}
	cl.down.Store(true)
	e := New(Options{Sources: []model.Source{a}, Store: st, Clusterer: cl, Logf: t.Logf})
	e.Once(context.Background())
	e.Once(context.Background())
	s := e.Status()
	if s.Sources[0].LastError != "" || s.Sources[0].New != 2 || s.Backlog != 2 || s.ClusterError == "" {
		t.Fatalf("while down %+v", s)
	}
	st.Close()

	// A restart, the embedder back: Run drains the backlog at once, one at a time (the store dedupes titles: two articles).
	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cl = &assignClusterer{st: st}
	e = New(Options{Sources: []model.Source{a}, Store: st, Clusterer: cl, Logf: t.Logf, Backlog: 1, Jitter: time.Hour})
	run(t, e)
	waitFor(t, "the backlog drained", func() bool { return e.Status().Backlog == 0 && cl.added.Load() == 2 })
	if n, _ := st.CountUnclustered(context.Background()); n != 0 {
		t.Fatalf("%d left", n)
	}
	if s := e.Status(); s.ClusterError != "" {
		t.Fatalf("after %+v", s)
	}
}
