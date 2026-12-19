package cluster

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

func randUnit(r *rand.Rand, n int) []float32 {
	v := make([]float32, n)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return embed.Normalize(v)
}

func TestFastDotWithinSlack(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{3, 384, 768, 1024} {
		for range 2000 {
			a, b := randUnit(r, n), randUnit(r, n)
			if d := fastDot(a, b) - dot(a, b); d > dotSlack/2 || d < -dotSlack/2 {
				t.Fatalf("n=%d: fastDot differs from dot by %g", n, d)
			}
		}
	}
}

// indexRandom indexes n events of random 384-dimension centroids and returns
// the clusterer and the centroids.
func indexRandom(t testing.TB, n int) (*Clusterer, [][]float32) {
	t.Helper()
	st := newTestStore(t)
	c := New(st, newFakeEmbedder(), Options{Threshold: 0.65, MergeThreshold: 0.85, Now: func() time.Time { return t0 }})
	r := rand.New(rand.NewPCG(3, 4))
	ctx := context.Background()
	cens := make([][]float32, n)
	err := st.Batch(ctx, func(ctx context.Context) error {
		var es []store.IndexEntry
		for i := range cens {
			cens[i] = randUnit(r, 384)
			e := model.Event{Title: "e", Centroid: cens[i], FirstSeen: t0, LastSeen: t0, Articles: 2, Sources: 2}
			if err := st.SaveEvent(ctx, &e); err != nil {
				return err
			}
			es = append(es, store.IndexEntry{EventID: e.ID, LastSeen: t0, Articles: 2, Norm: 2, Sketch: sketch(cens[i])})
		}
		return st.SaveIndex(ctx, es)
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, cens
}

// near returns a unit vector at cosine about sim of v.
func near(r *rand.Rand, v []float32, sim float64) []float32 {
	noise := randUnit(r, len(v))
	// Make noise orthogonal to v, then mix.
	d := dot(noise, v)
	for i := range noise {
		noise[i] -= float32(d) * v[i]
	}
	noise = embed.Normalize(noise)
	out := make([]float32, len(v))
	s := math.Sqrt(1 - sim*sim)
	for i := range out {
		out[i] = float32(sim)*v[i] + float32(s)*noise[i]
	}
	return embed.Normalize(out)
}

// The index scan finds the event a plain scan of every centroid finds, for
// queries at the bar and above.
func TestScanFindsNearest(t *testing.T) {
	c, cens := indexRandom(t, 3000)
	r := rand.New(rand.NewPCG(5, 6))
	var qs []*query
	var want []int64
	for range 600 {
		j := r.IntN(len(cens))
		v := near(r, cens[j], 0.66+0.3*r.Float64())
		qs = append(qs, &query{sketch: sketch(v), cut: cutFor(c.opts.Threshold)})
		want = append(want, int64(j+1))
	}
	if err := c.scan(context.Background(), qs, t0.Add(-time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	var missed, found int
	for i, q := range qs {
		found += len(q.found)
		if !slices.ContainsFunc(q.found, func(s scored) bool { return s.id == want[i] }) {
			missed++
		}
	}
	if missed > 0 {
		t.Fatalf("the scan missed %d of %d events at the bar or above", missed, len(qs))
	}
	// Random events are far: few candidates are read per query.
	if avg := float64(found) / float64(len(qs)); avg > 6 {
		t.Fatalf("%.1f candidates per query", avg)
	}
}

func TestCutFor(t *testing.T) {
	if c := cutFor(0.65); c < 90 || c > 105 {
		t.Fatalf("cut at 0.65: %d", c)
	}
	if cutFor(0.85) >= cutFor(0.65) {
		t.Fatal("a higher bar must cut closer")
	}
	a := sketch(randUnit(rand.New(rand.NewPCG(1, 1)), 384))
	if hamming(a, a) != 0 || hamming(a, nil) != sketchBits {
		t.Fatal("hamming")
	}
}

func BenchmarkScan(b *testing.B) {
	c, _ := indexRandom(b, 20000)
	r := rand.New(rand.NewPCG(7, 8))
	qs := make([]*query, 500)
	for b.Loop() {
		for i := range qs {
			qs[i] = &query{sketch: sketch(randUnit(r, 384)), cut: cutFor(0.65)}
		}
		if err := c.scan(context.Background(), qs, t0.Add(-time.Hour), 1); err != nil {
			b.Fatal(err)
		}
	}
}
