package watch

import (
	"context"
	"log"

	"github.com/Alexis-Marcel/sismo/internal/engine"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Clusterer is what the engine is given: it groups articles, and Load reads
// the active events back at start.
type Clusterer interface {
	engine.Clusterer
	Load(ctx context.Context) error
}

// Wrapped is a Clusterer that shows every event it changes to a Watcher.
type Wrapped struct {
	inner Clusterer
	w     *Watcher
}

// Wrap decorates a clusterer; with a nil watcher it only passes through.
func Wrap(inner Clusterer, w *Watcher) *Wrapped { return &Wrapped{inner: inner, w: w} }

// Add groups the articles and checks the changed events against the watches.
// A watch's error is logged: it never fails the batch.
func (c *Wrapped) Add(ctx context.Context, arts []model.Article) (changed, risen []model.Event, err error) {
	changed, risen, err = c.inner.Add(ctx, arts)
	if err == nil && c.w != nil && len(changed) > 0 {
		if werr := c.w.Changed(ctx, changed); werr != nil {
			log.Printf("watch error=%q", werr.Error())
		}
	}
	return changed, risen, err
}

// Load reads the active events back.
func (c *Wrapped) Load(ctx context.Context) error { return c.inner.Load(ctx) }

// Refresh rescores the active events when the wrapped clusterer can.
func (c *Wrapped) Refresh(ctx context.Context) ([]model.Event, error) {
	if r, ok := c.inner.(engine.Refresher); ok {
		return r.Refresh(ctx)
	}
	return nil, nil
}

var _ engine.Refresher = (*Wrapped)(nil)
