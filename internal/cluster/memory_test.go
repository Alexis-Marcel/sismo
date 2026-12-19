//go:build !race

package cluster

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

// TestBoundedMemory feeds a day of GDELT-like volume (200,000 articles, in
// batches of 500, nearly all with distinct titles: with the hash embedder
// each opens its own event) through the clusterer on a real SQLite store, and
// checks that the Go heap stays small: the events live in the store, not in
// memory. Refresh and a restart run on the way. It skips with -short, and
// under the race detector (too slow there; CI runs it in a step of its own).
func TestBoundedMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	const total, size, limit = 200_000, 500, 150 << 20
	ctx := context.Background()
	st := newTestStore(t)
	now := t0
	opts := Options{Now: func() time.Time { return now }}
	c := New(st, embed.NewHash(512), opts)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(1, 2))
	words := make([]string, 5000)
	for i := range words {
		words[i] = fmt.Sprintf("w%dx%d", i, r.IntN(1000))
	}
	// A few stories run by many outlets, so joins, merges and tallies work too.
	stories := make([]string, 50)
	for i := range stories {
		stories[i] = fmt.Sprintf("story %s %s %s %s %s", words[r.IntN(len(words))], words[r.IntN(len(words))],
			words[r.IntN(len(words))], words[r.IntN(len(words))], words[r.IntN(len(words))])
	}
	start := time.Now()
	check := func(label string) {
		t.Helper()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		n, _ := st.IndexSize(ctx)
		t.Logf("%s: heap in use %d MB, sys %d MB, %d indexed, %s", label, m.HeapInuse>>20, m.Sys>>20, n, time.Since(start).Round(time.Second))
		if m.HeapInuse > limit {
			t.Fatalf("%s: heap in use %d MB, over %d MB", label, m.HeapInuse>>20, limit>>20)
		}
	}
	for b := 0; b*size < total; b++ {
		// 200,000 articles over a day: one batch every 3.6 minutes.
		now = t0.Add(time.Duration(b) * 24 * time.Hour / time.Duration(total/size))
		arts := make([]model.Article, size)
		for i := range arts {
			n := b*size + i
			title := fmt.Sprintf("%s %s %s %s %s %d", words[r.IntN(len(words))], words[r.IntN(len(words))],
				words[r.IntN(len(words))], words[r.IntN(len(words))], words[r.IntN(len(words))], n)
			if r.IntN(20) == 0 {
				title = stories[r.IntN(len(stories))]
			}
			src := fmt.Sprintf("o%d.example.org", r.IntN(3000))
			arts[i] = model.Article{URL: fmt.Sprintf("https://%s/%d", src, n), Title: title, Source: src,
				Country: "FR", Lang: "en", Origin: "gdelt", Published: now, Fetched: now}
		}
		stored, err := st.AddArticles(ctx, arts)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Add(ctx, stored); err != nil {
			t.Fatal(err)
		}
		if done := (b + 1) * size; done%50_000 == 0 {
			if _, err := c.Refresh(ctx); err != nil {
				t.Fatal(err)
			}
			check(fmt.Sprintf("%d articles", done))
			if done == 100_000 { // a restart
				c = New(st, embed.NewHash(512), opts)
				if err := c.Load(ctx); err != nil {
					t.Fatal(err)
				}
				check("after a restart")
			}
		}
	}
	// The stories were grouped, not left as lone events.
	var big int
	err := st.db.QueryRow(`SELECT count(*) FROM events WHERE articles >= 100`).Scan(&big)
	if err != nil || big < len(stories)/2 {
		t.Fatalf("%d events of 100 articles or more, want about %d (%v)", big, len(stories), err)
	}
}
