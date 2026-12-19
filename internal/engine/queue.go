package engine

import (
	"context"
	"errors"
	"runtime/metrics"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Queuer is a Store whose articles in no event yet are a queue on disk: those
// the clusterer could not take (its embedder down or asleep, the process
// stopped between storing and clustering, a fetch bigger than a batch). The
// engine drains it in bounded batches, curated sources first, so nothing is
// lost and nothing piles up in memory. Articles published before since are
// not in the queue: skipped for good, they leave with the retention.
type Queuer interface {
	Queue(ctx context.Context, since time.Time, limit int) ([]model.Article, error)
	CountQueue(ctx context.Context, since time.Time) (queued, skipped int, err error)
}

// drained is how many articles were clustered at a time.
type drained struct {
	at time.Time
	n  int
}

// rateSpan is the span the drain rate is measured over.
const rateSpan = 10 * time.Minute

// backlogLoop drains the queue at start, then every BacklogEvery; a drain
// that stopped on its budget, the queue not empty, goes on at once.
func (e *Engine) backlogLoop(ctx context.Context, q Queuer) {
	t := time.NewTicker(e.o.BacklogEvery)
	defer t.Stop()
	for {
		if e.drain(ctx, q) {
			if ctx.Err() != nil {
				return
			}
			continue // more to do: the fetches had their turn between batches
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// drain clusters the queue, Backlog articles at a time, at most DrainBudget
// in all, and releases the ingest lock between batches so fetches go on. It
// stops when the queue is empty or the clusterer fails (the embedder asleep:
// one batch read from disk is the probe). It reports whether it stopped on its
// budget with more to do. What it clusters is quiet: an event rising in it is
// reported only if it still rises with fresh news.
func (e *Engine) drain(ctx context.Context, q Queuer) (more bool) {
	done := 0
	for ctx.Err() == nil {
		since := time.Now().Add(-e.o.Window)
		e.ingest.Lock()
		arts, err := q.Queue(ctx, since, min(e.o.Backlog, e.o.DrainBudget-done))
		var cerr error
		if err == nil && len(arts) > 0 {
			_, _, cerr = e.cluster(ctx, arts, true)
		}
		n, skipped, nerr := q.CountQueue(ctx, since)
		e.ingest.Unlock()
		if err != nil || nerr != nil {
			if ctx.Err() == nil {
				e.o.Logf("queue error=%q", errors.Join(err, nerr).Error())
			}
			return false
		}
		e.mu.Lock()
		e.backlog, e.skipped = n, skipped
		e.mu.Unlock()
		if cerr != nil || len(arts) == 0 || n == 0 {
			return false
		}
		done += len(arts)
		e.o.Logf("queue clustered=%d left=%d", len(arts), n)
		if done >= e.o.DrainBudget {
			return true
		}
	}
	return false
}

// noteClustered counts articles clustered now, for the drain rate. Called
// with e.mu held.
func (e *Engine) noteClustered(n int) {
	now := time.Now()
	e.clustered = append(e.clustered, drained{now, n})
	i := 0
	for i < len(e.clustered) && now.Sub(e.clustered[i].at) > rateSpan {
		i++
	}
	e.clustered = e.clustered[i:]
}

// drainRate is the articles clustered a minute over the last rateSpan.
// Called with e.mu held.
func (e *Engine) drainRate(now time.Time) float64 {
	n := 0
	for _, d := range e.clustered {
		if now.Sub(d.at) <= rateSpan {
			n += d.n
		}
	}
	return float64(n) / rateSpan.Minutes()
}

// embedderState names the clusterer's state for Status. Called with e.mu
// held.
func (e *Engine) embedderState() string {
	switch {
	case e.o.Clusterer == nil:
		return "none"
	case e.clusterErr == nil:
		return "up"
	case errors.Is(e.clusterErr, embed.ErrUnavailable):
		return "unavailable"
	default:
		return "failing"
	}
}

// heapBytes is the Go heap in use: the memory of live and not yet swept
// objects.
func heapBytes() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}
