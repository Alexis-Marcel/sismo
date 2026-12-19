package cluster

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// testStore is the SQLite store in a temporary directory, with a reader to
// look at what the clusterer wrote.
type testStore struct {
	*store.Store
	db *sql.DB
}

func newTestStore(t testing.TB) *testStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sismo.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); st.Close() })
	return &testStore{Store: st, db: db}
}

// event returns a stored event.
func (s *testStore) event(t testing.TB, id int64) model.Event {
	t.Helper()
	e, _, err := s.Event(context.Background(), id)
	if err != nil {
		t.Fatalf("event %d: %v", id, err)
	}
	return e
}

// eventOf returns the event of the article with that title.
func (s *testStore) eventOf(t testing.TB, title string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(`SELECT event_id FROM articles WHERE title = ?`, title).Scan(&id); err != nil {
		t.Fatalf("no article %q: %v", title, err)
	}
	return id
}

// indexed counts the events in the index.
func (s *testStore) indexed(t testing.TB) int {
	t.Helper()
	n, err := s.IndexSize(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// fakeEmbedder returns the vector registered for a text; topic descriptions
// get one axis each (axes 0-10), stories use the axes after.
type fakeEmbedder struct{ vecs map[string][]float32 }

const dim = 16

func axis(i int) []float32 {
	v := make([]float32, dim)
	v[i] = 1
	return v
}

// mix returns the normalised weighted sum of axes: mix(11, 1, 0, 0.2) is
// mostly axis 11 with a bit of axis 0.
func mix(pairs ...float32) []float32 {
	v := make([]float32, dim)
	for i := 0; i+1 < len(pairs); i += 2 {
		v[int(pairs[i])] += pairs[i+1]
	}
	return embed.Normalize(v)
}

func newFakeEmbedder() *fakeEmbedder {
	f := &fakeEmbedder{vecs: map[string][]float32{}}
	for i, t := range model.Topics {
		f.vecs[TopicDescriptions[t]] = axis(i)
	}
	return f
}

func (f *fakeEmbedder) Name() string { return "fake" }

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v, ok := f.vecs[t]
		if !ok {
			return nil, fmt.Errorf("fake embedder: unknown text %q", t)
		}
		out[i] = slices.Clone(v)
	}
	return out, nil
}
