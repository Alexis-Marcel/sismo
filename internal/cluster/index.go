package cluster

import (
	"context"
	"encoding/binary"
	"math"
	"math/bits"
	"sync"
	"time"
)

// Candidates come from the store, not from memory: each indexed event keeps
// a sketch of its centroid, one bit per fixed random hyperplane (the side of
// it the centroid lies on). Two vectors at angle θ fall on different sides of
// a random hyperplane with probability θ/π, so the number of bits two
// sketches differ by (their Hamming distance) estimates the angle between the
// vectors: with 256 bits, a cosine of 0.65 differs by 70 bits on average
// (standard deviation 7), an unrelated pair (cosine 0 to 0.3) by 100 to 128.
//
// A batch scans the index once: each of its articles keeps the events whose
// sketch is within cutFor(bar) bits of its own, at most maxCandidates, the
// closest first. Only those events are read and compared exactly. The cut sits
// four standard deviations above the mean distance at the bar, so an event
// that reaches the bar is missed about once in 30,000.
//
// Banded LSH (an index of a few bits per band, looked up rather than scanned)
// was weighed and set aside: with 16 bands of 8 bits it finds only 72% of
// the events at a cosine of 0.65, and enough bands to find 99% would write a
// hundred rows per event. A scan of 40-byte rows costs about a microsecond an
// event per batch.

// sketchBits is the length of a sketch.
const sketchBits = 256

// maxCandidates bounds the events read for one article (or one event, for
// the merge pass).
const maxCandidates = 64

// sketchSD is how many standard deviations above the mean distance at the
// bar the cut sits.
const sketchSD = 4.0

// planes holds the hyperplanes of each dimension, made once.
var planes sync.Map // int -> [][]float32

// planesFor returns sketchBits hyperplanes of dimension n. They are derived
// from a fixed seed with a generator of this package (splitmix64, Box-Muller),
// never from math/rand, so stored sketches stay valid across Go releases.
func planesFor(n int) [][]float32 {
	if p, ok := planes.Load(n); ok {
		return p.([][]float32)
	}
	x := uint64(0x5157_4d4f_0000_0000) ^ uint64(n)
	next := func() float64 { // uniform in (0, 1)
		x += 0x9e3779b97f4a7c15
		z := x
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		z ^= z >> 31
		return (float64(z>>11) + 0.5) / (1 << 53)
	}
	ps := make([][]float32, sketchBits)
	for i := range ps {
		p := make([]float32, n)
		for j := range p {
			p[j] = float32(math.Sqrt(-2*math.Log(next())) * math.Cos(2*math.Pi*next()))
		}
		ps[i] = p
	}
	p, _ := planes.LoadOrStore(n, ps)
	return p.([][]float32)
}

// sketch returns the sign bits of v against the hyperplanes.
func sketch(v []float32) []byte {
	out := make([]byte, sketchBits/8)
	if len(v) == 0 {
		return out
	}
	for i, p := range planesFor(len(v)) {
		var d float32
		for j, x := range v {
			d += x * p[j]
		}
		if d >= 0 {
			out[i/8] |= 1 << (i % 8)
		}
	}
	return out
}

// hamming counts the bits two sketches differ by; sketches of another length
// are as far as can be.
func hamming(a, b []byte) int {
	if len(a) != sketchBits/8 || len(b) != sketchBits/8 {
		return sketchBits
	}
	n := 0
	for i := 0; i < sketchBits/8; i += 8 {
		n += bits.OnesCount64(binary.LittleEndian.Uint64(a[i:]) ^ binary.LittleEndian.Uint64(b[i:]))
	}
	return n
}

// cutFor is the Hamming distance under which an event may reach a cosine of
// bar with the sketched vector.
func cutFor(bar float64) int {
	bar = min(max(bar, -1), 1)
	h := math.Acos(bar) / math.Pi
	n := float64(sketchBits)
	return int(math.Ceil(n*h + sketchSD*math.Sqrt(n*h*(1-h))))
}

// query is one vector looking for candidates in the index.
type query struct {
	sketch []byte
	cut    int
	skip   int64    // an event never to return (the event itself, in the merge pass)
	found  []scored // the closest so far, at most maxCandidates
	worst  int      // index in found of the farthest, when full
}

type scored struct {
	id   int64
	dist int
}

func (q *query) offer(id int64, d int) {
	if d > q.cut || id == q.skip {
		return
	}
	if len(q.found) < maxCandidates {
		q.found = append(q.found, scored{id, d})
		if len(q.found) == maxCandidates {
			q.findWorst()
		}
		return
	}
	if d >= q.found[q.worst].dist {
		return
	}
	q.found[q.worst] = scored{id, d}
	q.findWorst()
}

func (q *query) findWorst() {
	q.worst = 0
	for i, s := range q.found {
		if s.dist > q.found[q.worst].dist {
			q.worst = i
		}
	}
}

// scan runs the queries over the events indexed since then with at least
// minArticles articles, in one pass over the index.
func (c *Clusterer) scan(ctx context.Context, qs []*query, since time.Time, minArticles int) error {
	if len(qs) == 0 {
		return nil
	}
	return c.st.ScanIndex(ctx, since, minArticles, func(id int64, sk []byte) {
		if len(sk) != sketchBits/8 {
			return
		}
		a0, a1 := binary.LittleEndian.Uint64(sk), binary.LittleEndian.Uint64(sk[8:])
		a2, a3 := binary.LittleEndian.Uint64(sk[16:]), binary.LittleEndian.Uint64(sk[24:])
		for _, q := range qs {
			b := q.sketch
			d := bits.OnesCount64(a0^binary.LittleEndian.Uint64(b)) + bits.OnesCount64(a1^binary.LittleEndian.Uint64(b[8:])) +
				bits.OnesCount64(a2^binary.LittleEndian.Uint64(b[16:])) + bits.OnesCount64(a3^binary.LittleEndian.Uint64(b[24:]))
			if d <= q.cut {
				q.offer(id, d)
			}
		}
	})
}
