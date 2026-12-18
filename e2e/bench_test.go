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

// articles makes n articles from 40 outlets, story i%stories each.
func articles(prefix string, n, stories int, now time.Time) []model.Article {
	arts := make([]model.Article, n)
	countries := []string{"US", "FR", "DE", "GB", "JP", "BR", "IN", "ZA"}
	for i := range arts {
		src := fmt.Sprintf("outlet%d.example.org", i%40)
		arts[i] = model.Article{
			URL:       fmt.Sprintf("https://%s/%s/%d", src, prefix, i),
			Title:     fmt.Sprintf("story %d: headline %s %d about the world", i%stories, prefix, i),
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
		arts := articles("add"+strconv.Itoa(i), 5000, 5000, now)
		if _, err := st.AddArticles(ctx, arts); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkClusterAdd clusters 1,000 new articles against 5,000 active
// events of 768-dimension vectors. Each round adds events, so the active set
// grows past 5,000 with b.N; run it with -benchtime=1x..5x.
func BenchmarkClusterAdd(b *testing.B) {
	ctx := context.Background()
	st := openStore(b)
	now := time.Now()
	cl := cluster.New(st, groupEmbedder{}, cluster.Options{})
	seed, err := st.AddArticles(ctx, articles("seed", 5000, 5000, now))
	if err != nil {
		b.Fatal(err)
	}
	if _, _, err := cl.Add(ctx, seed); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		// Half join known stories, half are new ones.
		arts := articles("round"+strconv.Itoa(i), 1000, 10000, now)
		fresh, err := st.AddArticles(ctx, arts)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if _, _, err := cl.Add(ctx, fresh); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWorldEvents calls world_events over MCP on a store of 20,000
// articles in 4,000 events.
func BenchmarkWorldEvents(b *testing.B) {
	ctx := context.Background()
	st := openStore(b)
	now := time.Now()
	cl := cluster.New(st, groupEmbedder{}, cluster.Options{})
	for i := range 4 {
		fresh, err := st.AddArticles(ctx, articles("w"+strconv.Itoa(i), 5000, 4000, now))
		if err != nil {
			b.Fatal(err)
		}
		if _, _, err := cl.Add(ctx, fresh); err != nil {
			b.Fatal(err)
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
