package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func TestBatchCommitsTogether(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	added, err := s.AddArticles(ctx, []model.Article{art(1, "example.org", "One", now), art(2, "example.org", "Two", now)})
	if err != nil {
		t.Fatal(err)
	}
	ev := model.Event{Title: "One", FirstSeen: now, LastSeen: now, Centroid: []float32{1, 0}}
	err = s.Batch(ctx, func(ctx context.Context) error {
		if err := s.SaveEvent(ctx, &ev); err != nil {
			return err
		}
		for _, a := range added {
			if err := s.Assign(ctx, a.ID, ev.ID); err != nil {
				return err
			}
		}
		// The batch reads its own writes; others still see the last commit.
		if _, arts, err := s.Event(ctx, ev.ID); err != nil || len(arts) != 2 {
			t.Errorf("inside: %d articles, %v", len(arts), err)
		}
		if _, _, err := s.Event(context.Background(), ev.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("outside before commit: %v", err)
		}
		// A nested batch joins this one.
		return s.Batch(ctx, func(ctx context.Context) error { ev.Score = 2; return s.SaveEvent(ctx, &ev) })
	})
	if err != nil {
		t.Fatal(err)
	}
	got, arts, err := s.Event(ctx, ev.ID)
	if err != nil || len(arts) != 2 || got.Score != 2 {
		t.Fatalf("after: %+v %d articles, %v", got, len(arts), err)
	}
	// Writers outside the batch work again.
	if _, err := s.AddArticles(ctx, []model.Article{art(3, "example.org", "Three", now)}); err != nil {
		t.Fatal(err)
	}
}

func TestBatchKeepsWritesOnError(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	ev := model.Event{Title: "Kept", FirstSeen: now, LastSeen: now}
	boom := errors.New("boom")
	err := s.Batch(ctx, func(ctx context.Context) error {
		if err := s.SaveEvent(ctx, &ev); err != nil {
			return err
		}
		// A failing statement does not undo what came before it.
		if err := s.Assign(ctx, 999, ev.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("assign missing article: %v", err)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if _, _, err := s.Event(ctx, ev.ID); err != nil {
		t.Fatalf("event written before the error is lost: %v", err)
	}
}

func TestBatchCancelledContextStillCommits(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	ev := model.Event{Title: "Late", FirstSeen: now, LastSeen: now}
	c, cancel := context.WithCancel(ctx)
	err := s.Batch(c, func(c context.Context) error {
		err := s.SaveEvent(c, &ev)
		cancel()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Event(ctx, ev.ID); err != nil {
		t.Fatalf("event lost: %v", err)
	}
}

func TestEventArticles(t *testing.T) {
	s, _ := open(t)
	now := time.Now().Truncate(time.Millisecond)
	added, err := s.AddArticles(ctx, []model.Article{
		art(1, "a.example.org", "Late", now), art(2, "b.example.org", "Early", now.Add(-time.Hour)),
		art(3, "c.example.org", "Other", now), art(4, "d.example.org", "Loose", now),
	})
	if err != nil {
		t.Fatal(err)
	}
	e1, e2 := model.Event{Title: "1", FirstSeen: now, LastSeen: now}, model.Event{Title: "2", FirstSeen: now, LastSeen: now}
	for _, e := range []*model.Event{&e1, &e2} {
		if err := s.SaveEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []int64{e1.ID, e1.ID, e2.ID} {
		if err := s.Assign(ctx, added[i].ID, id); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.EventArticles(ctx, []int64{e1.ID, e2.ID, 999})
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || len(m[e1.ID]) != 2 || len(m[e2.ID]) != 1 || len(m[999]) != 0 {
		t.Fatalf("got %v", m)
	}
	// Same order and fields as Event, summaries left out.
	_, want, _ := s.Event(ctx, e1.ID)
	for i := range want {
		want[i].Summary = ""
	}
	if fmt.Sprint(m[e1.ID]) != fmt.Sprint(want) {
		t.Fatalf("event 1:\n got %v\nwant %v", m[e1.ID], want)
	}
	if m, err := s.EventArticles(ctx, nil); err != nil || len(m) != 0 {
		t.Fatalf("no ids: %v %v", m, err)
	}
}

// BenchmarkEventWrites saves 1,000 events of 768-dimension centroids and
// assigns one article to each, one statement at a time or in one batch.
func BenchmarkEventWrites(b *testing.B) {
	for _, batched := range []bool{false, true} {
		b.Run(fmt.Sprintf("batch=%v", batched), func(b *testing.B) {
			s, err := Open(b.TempDir() + "/bench.db")
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			now := time.Now()
			vec := make([]float32, 768)
			for i := 0; b.Loop(); i++ {
				arts := make([]model.Article, 1000)
				for j := range arts {
					arts[j] = art(i*1000+j, "example.org", fmt.Sprintf("title %d %d", i, j), now)
				}
				added, err := s.AddArticles(ctx, arts)
				if err != nil {
					b.Fatal(err)
				}
				write := func(ctx context.Context) error {
					for _, a := range added {
						ev := model.Event{Title: a.Title, FirstSeen: now, LastSeen: now, Centroid: vec}
						if err := s.SaveEvent(ctx, &ev); err != nil {
							return err
						}
						if err := s.Assign(ctx, a.ID, ev.ID); err != nil {
							return err
						}
					}
					return nil
				}
				if batched {
					err = s.Batch(ctx, write)
				} else {
					err = write(ctx)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
