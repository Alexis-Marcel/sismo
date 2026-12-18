package cluster

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

// fakeStore keeps events and articles in memory.
type fakeStore struct {
	mu       sync.Mutex
	events   map[int64]model.Event
	articles map[int64]model.Article
	saves    int
}

func newFakeStore() *fakeStore {
	return &fakeStore{events: map[int64]model.Event{}, articles: map[int64]model.Article{}}
}

func (f *fakeStore) AddArticles(_ context.Context, arts []model.Article) ([]model.Article, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(arts)
	for i := range out {
		out[i].ID = int64(len(f.articles) + 1)
		f.articles[out[i].ID] = out[i]
	}
	return out, nil
}

func (f *fakeStore) SaveEvent(_ context.Context, e *model.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.ID == 0 {
		e.ID = int64(len(f.events) + 1)
	}
	f.saves++
	c := *e
	c.Centroid = slices.Clone(e.Centroid)
	f.events[e.ID] = c
	return nil
}

func (f *fakeStore) Assign(_ context.Context, articleID, eventID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.articles[articleID]
	if !ok {
		return fmt.Errorf("no article %d", articleID)
	}
	a.EventID = eventID
	f.articles[articleID] = a
	return nil
}

func (f *fakeStore) ActiveEvents(_ context.Context, since time.Time) ([]model.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Event
	for _, e := range f.events {
		if !e.LastSeen.Before(since) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) Events(context.Context, model.EventQuery) ([]model.Event, error) {
	return nil, nil
}

func (f *fakeStore) Event(_ context.Context, id int64) (model.Event, []model.Article, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var arts []model.Article
	for _, a := range f.articles {
		if a.EventID == id {
			arts = append(arts, a)
		}
	}
	slices.SortFunc(arts, func(a, b model.Article) int { return int(a.ID - b.ID) })
	return f.events[id], arts, nil
}

func (f *fakeStore) Search(context.Context, string, time.Time, int) ([]model.Article, error) {
	return nil, nil
}
func (f *fakeStore) Prune(context.Context, time.Time) error { return nil }
func (f *fakeStore) Close() error                           { return nil }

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
