package cluster

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"

	"github.com/Alexis-Marcel/sismo/internal/embed"
)

// Sentence models put every text in a narrow cone, and each language in a
// narrower one: the mean of many unrelated headlines is far from zero, two
// unrelated headlines of one language score high, and texts the model barely
// understands (a one-word title, an outlet's name, a language it hardly
// knows) sit close to the mean and so close to each other: 0.75 to 0.84 for
// "Χαμός - ΤΑ ΝΕΑ", "Darko Lazić o Bariču" and "Respublika - Naujienų ir
// žinių portalas". Such hubs gathered unrelated local news of a dozen
// countries into one event.
//
// The clusterer therefore compares vectors once their language's mean is
// removed (the mean of every article when the language has too few):
// unrelated texts drop (0.84 to 0.74 with the global mean alone) while one
// story told in two languages keeps its score (the same quake in French and
// Japanese, 0.88 then 0.87). An article whose raw direction is mostly the
// global mean's is generic: it says little the model can tell apart, and it
// neither joins nor gathers an event.

// meanMin is how many vectors a mean needs before it is used.
const meanMin = 100

// genericHub is the cosine with the mean direction from which an article is
// generic. Headlines of real stories measured 0 to 0.4, outlet frames and
// one-word titles 0.55 to 0.75.
const genericHub = 0.5

// mean is a running mean of unit vectors.
type mean struct {
	sum []float64
	n   int
}

func (m *mean) add(v []float32) {
	if len(m.sum) != len(v) {
		m.sum, m.n = make([]float64, len(v)), 0
	}
	for i, x := range v {
		m.sum[i] += float64(x)
	}
	m.n++
}

// vec is the mean, nil while it has fewer than meanMin vectors.
func (m *mean) vec() []float32 {
	if m.n < meanMin {
		return nil
	}
	out := make([]float32, len(m.sum))
	for i, x := range m.sum {
		out[i] = float32(x / float64(m.n))
	}
	return out
}

// space centres the vectors the clusterer compares.
type space struct {
	all   mean
	langs map[string]*mean
	mus   map[string][]float32 // the means in use, set by update; "" is the global one
}

// add records the raw unit vector of an article of that language.
func (sp *space) add(v []float32, lang string) {
	if sp.langs == nil {
		sp.langs = map[string]*mean{}
	}
	sp.all.add(v)
	if lang != "" {
		m := sp.langs[lang]
		if m == nil {
			m = &mean{}
			sp.langs[lang] = m
		}
		m.add(v)
	}
}

// update recomputes the means in use from what was added.
func (sp *space) update() {
	sp.mus = map[string][]float32{}
	if mu := sp.all.vec(); mu != nil {
		sp.mus[""] = mu
	}
	for l, m := range sp.langs {
		if mu := m.vec(); mu != nil {
			sp.mus[l] = mu
		}
	}
}

// center returns the unit vector of v minus its language's mean (the global
// mean when the language has too few vectors), v itself without any mean.
func (sp *space) center(v []float32, lang string) []float32 {
	mu, ok := sp.mus[lang]
	if !ok {
		mu = sp.mus[""]
	}
	if len(mu) != len(v) {
		return v
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x - mu[i]
	}
	return embed.Normalize(out)
}

// generic reports whether a raw unit vector points mostly along the global mean.
func (sp *space) generic(v []float32) bool {
	mu := sp.mus[""]
	if len(mu) != len(v) {
		return false
	}
	var d, n float64
	for i, x := range v {
		d += float64(x) * float64(mu[i])
		n += float64(mu[i]) * float64(mu[i])
	}
	return n > 0 && d/math.Sqrt(n) >= genericHub
}

// savedSpace is the means as written to Options.MeansPath.
type savedSpace struct {
	All   savedMean            `json:"all"`
	Langs map[string]savedMean `json:"langs"`
}

type savedMean struct {
	Sum []float64 `json:"sum"`
	N   int       `json:"n"`
}

// save writes the running means to path (atomically), so a restart compares
// new articles in the same space as the reloaded centroids.
func (sp *space) save(path string) error {
	out := savedSpace{All: savedMean{sp.all.sum, sp.all.n}, Langs: map[string]savedMean{}}
	for l, m := range sp.langs {
		out.Langs[l] = savedMean{m.sum, m.n}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// load reads means saved by save; a missing file is no error.
func (sp *space) load(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var in savedSpace
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	sp.all = mean{sum: in.All.Sum, n: in.All.N}
	sp.langs = map[string]*mean{}
	for l, m := range in.Langs {
		sp.langs[l] = &mean{sum: m.Sum, n: m.N}
	}
	sp.update()
	return nil
}

// dot is the cosine of two unit vectors. Every vector the clusterer compares
// (centred articles, seeds, centroids, prototypes) is kept normalised, so the
// norms embed.Cosine recomputes are not needed on the hot path.
func dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var d float32
	for i, x := range a {
		d += x * b[i]
	}
	return float64(d)
}

// dotSlack bounds how far fastDot and dot can each stray from the exact
// product of two unit vectors: float32 summation of n terms errs by at most
// about n·2⁻²⁴·Σ|aᵢbᵢ| ≤ n·6e-8 (Cauchy-Schwarz), 6e-5 for n = 1024. The
// slack covers both errors for vectors of up to 1024 dimensions with room
// to spare; longer vectors fall back to dot.
const dotSlack = 1e-3

// fastDot is dot with eight independent accumulators, so the additions
// overlap instead of waiting on each other. It may differ from dot by up to
// dotSlack; callers use it only to skip rows far below a bar.
func fastDot(a, b []float32) float64 {
	if len(a) != len(b) || len(a) > 1024 {
		return dot(a, b)
	}
	b = b[:len(a)]
	var s0, s1, s2, s3, s4, s5, s6, s7 float32
	i := 0
	for ; i+8 <= len(a); i += 8 {
		x, y := a[i:i+8:i+8], b[i:i+8:i+8]
		s0 += x[0] * y[0]
		s1 += x[1] * y[1]
		s2 += x[2] * y[2]
		s3 += x[3] * y[3]
		s4 += x[4] * y[4]
		s5 += x[5] * y[5]
		s6 += x[6] * y[6]
		s7 += x[7] * y[7]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return float64(((s0 + s1) + (s2 + s3)) + ((s4 + s5) + (s6 + s7)))
}
