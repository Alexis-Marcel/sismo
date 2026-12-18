package e2e

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/cluster"
	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/mcpserver"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

const dim = 768

// groupEmbedder gives a text starting with "story N:" a vector near story N's
// own random direction, so N groups articles into one event; any other text
// gets a random vector of its own.
type groupEmbedder struct{}

func (groupEmbedder) Name() string { return "fake:768" }

func (groupEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		h := fnv.New64a()
		h.Write([]byte(t))
		seed := h.Sum64()
		if id, ok := storyID(t); ok {
			seed = uint64(id)
		}
		r := rand.New(rand.NewPCG(seed, 1))
		noise := rand.New(rand.NewPCG(h.Sum64(), 2))
		v := make([]float32, dim)
		for j := range v {
			v[j] = float32(r.NormFloat64() + 0.2*noise.NormFloat64())
		}
		out[i] = embed.Normalize(v)
	}
	return out, nil
}

func storyID(t string) (int, bool) {
	rest, ok := strings.CutPrefix(t, "story ")
	if !ok {
		return 0, false
	}
	n, _, _ := strings.Cut(rest, ":")
	id, err := strconv.Atoi(n)
	return id, err == nil
}

// articles makes n articles from 40 outlets, story base+i%stories each.
func articles(prefix string, n, base, stories int, now time.Time) []model.Article {
	arts := make([]model.Article, n)
	countries := []string{"US", "FR", "DE", "GB", "JP", "BR", "IN", "ZA"}
	for i := range arts {
		src := fmt.Sprintf("outlet%d.example.org", i%40)
		arts[i] = model.Article{
			URL:       fmt.Sprintf("https://%s/%s/%d", src, prefix, i),
			Title:     fmt.Sprintf("story %d: headline %s %d about the world", base+i%stories, prefix, i),
			Summary:   "A summary sentence of reasonable length that says what happened and where.",
			Source:    src,
			Country:   countries[i%len(countries)],
			Lang:      "en",
			Origin:    "rss",
			Places:    []string{countries[(i+1)%len(countries)]},
			Published: now.Add(-time.Duration(i%600) * time.Minute),
			Fetched:   now,
		}
	}
	return arts
}

func openStore(b *testing.B) *store.Store {
	st, err := store.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	return st
}

// BenchmarkStoreAddArticles stores 5,000 new articles in one call.
func BenchmarkStoreAddArticles(b *testing.B) {
	ctx := context.Background()
	st := openStore(b)
	now := time.Now()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		arts := articles("add"+strconv.Itoa(i), 5000, 0, 5000, now)
		if _, err := st.AddArticles(ctx, arts); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkClusterAdd clusters 1,000 new articles against 5,000 active
// events of 768-dimension vectors: half join known stories, half open new
// ones, so the active set grows by 500 events a round; run it with
// -benchtime=1x..5x.
func BenchmarkClusterAdd(b *testing.B) {
	ctx := context.Background()
	st := openStore(b)
	now := time.Now()
	cl := cluster.New(st, groupEmbedder{}, cluster.Options{})
	seed, err := st.AddArticles(ctx, articles("seed", 5000, 0, 5000, now))
	if err != nil {
		b.Fatal(err)
	}
	if err := st.Batch(ctx, func(ctx context.Context) error { _, _, err := cl.Add(ctx, seed); return err }); err != nil {
		b.Fatal(err)
	}
	if n, _ := st.CountEvents(ctx, now.Add(-48*time.Hour)); n != 5000 {
		b.Fatalf("%d events after the seed, want 5000", n)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		// Half join known stories, half are new ones.
		arts := articles("round"+strconv.Itoa(i), 1000, 4500+500*i, 1000, now)
		fresh, err := st.AddArticles(ctx, arts)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		// The engine groups a round's writes in one transaction.
		if err := st.Batch(ctx, func(ctx context.Context) error { _, _, err := cl.Add(ctx, fresh); return err }); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	if n, _ := st.CountEvents(ctx, now.Add(-48*time.Hour)); n != 5000+500*b.N {
		b.Errorf("%d events after %d rounds, want %d", n, b.N, 5000+500*b.N)
	}
}

// BenchmarkWorldEvents calls world_events over MCP on a store of 20,000
// articles in 4,000 events (written straight to the store: the clusterer's
// speed is BenchmarkClusterAdd's business).
func BenchmarkWorldEvents(b *testing.B) {
	ctx := context.Background()
	st := openStore(b)
	now := time.Now()
	const events = 4000
	vecs, _ := groupEmbedder{}.Embed(ctx, []string{"centroid"})
	evs := make([]model.Event, events)
	for i := range evs {
		evs[i] = model.Event{Title: fmt.Sprintf("story %d", i), Topic: model.Topics[i%len(model.Topics)],
			FirstSeen: now.Add(-6 * time.Hour), LastSeen: now.Add(-time.Duration(i%600) * time.Minute),
			Articles: 5, Sources: 5, Countries: []string{"DE", "FR", "US"}, Langs: []string{"en"},
			Score: float64(i % 997), Velocity: 1, Rising: i%50 == 0, Centroid: vecs[0]}
		if err := st.SaveEvent(ctx, &evs[i]); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 4 {
		fresh, err := st.AddArticles(ctx, articles("w"+strconv.Itoa(i), 5000, 0, events, now))
		if err != nil {
			b.Fatal(err)
		}
		for j, a := range fresh {
			if err := st.Assign(ctx, a.ID, evs[j%events].ID); err != nil {
				b.Fatal(err)
			}
		}
	}
	log.SetOutput(io.Discard) // one line per tool call
	b.Cleanup(func() { log.SetOutput(os.Stderr) })
	s := &sismo{st: st, srv: mcpserver.New(mcpserver.Options{Store: st, Version: "bench"})}
	cs := s.client(b, nil)
	for _, args := range []map[string]any{{}, {"limit": 50, "detail": true}} {
		b.Run(fmt.Sprintf("detail=%v", args["detail"] != nil), func(b *testing.B) {
			for b.Loop() {
				var out struct {
					Events []map[string]any `json:"events"`
				}
				call(b, cs, "world_events", args, &out)
				if len(out.Events) == 0 {
					b.Fatal("no events")
				}
			}
		})
	}
}
