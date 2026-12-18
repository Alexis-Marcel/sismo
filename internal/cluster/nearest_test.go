package cluster

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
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

// nearestScan is nearest without the fast skip: the plain scan it must match.
func nearestScanIDs(c *Clusterer, v []float32, now time.Time) (int64, float64) {
	var best int64
	bestSim := c.opts.Threshold
	for _, s := range c.events {
		if sim := dot(v, s.ev.Centroid); sim >= bestSim && (best == 0 || sim > bestSim || s.ev.ID < best) {
			best, bestSim = s.ev.ID, sim
		}
	}
	return best, bestSim
}

func benchClusterer(n int) (*Clusterer, *rand.Rand) {
	r := rand.New(rand.NewPCG(3, 4))
	c := New(newFakeStore(), newFakeEmbedder(), Options{Threshold: 0.8, MergeThreshold: 0.95, Now: func() time.Time { return t0 }})
	for i := range n {
		cen := randUnit(r, 384)
		c.events[int64(i+1)] = &state{ev: model.Event{ID: int64(i + 1), Centroid: cen, LastSeen: t0}}
	}
	return c, r
}

func TestNearestMatchesPlainScan(t *testing.T) {
	c, r := benchClusterer(500)
	for i := range 500 {
		var v []float32
		if i%2 == 0 {
			// close to an event, so the bar is reached
			s := c.events[int64(r.IntN(500)+1)]
			v = make([]float32, 384)
			noise := randUnit(r, 384)
			for j := range v {
				v[j] = s.ev.Centroid[j] + 0.4*noise[j]
			}
			v = embed.Normalize(v)
		} else {
			v = randUnit(r, 384)
		}
		want, _ := nearestScanIDs(c, v, t0)
		got := c.nearest(v, "", t0)
		var gotID int64
		if got != nil {
			gotID = got.ev.ID
		}
		if gotID != want {
			t.Fatalf("query %d: nearest %d, plain scan %d", i, gotID, want)
		}
	}
}

func BenchmarkNearest(b *testing.B) {
	c, r := benchClusterer(5000)
	qs := make([][]float32, 64)
	for i := range qs {
		qs[i] = randUnit(r, 384)
	}
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		c.nearest(qs[i%len(qs)], "", t0)
	}
}
