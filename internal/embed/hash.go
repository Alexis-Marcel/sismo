package embed

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"
	"unicode"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Hash is an embedder without a model: the hashing trick over words and
// character trigrams. Deterministic, offline and fast, but blind to meaning:
// "quake" and "earthquake" share trigrams, "quake" and "séisme" share nothing.
type Hash struct{ dim int }

// NewHash returns a hashing embedder of dim dimensions (512 when dim <= 0).
func NewHash(dim int) model.Embedder {
	if dim <= 0 {
		dim = 512
	}
	return &Hash{dim: dim}
}

// Name implements model.Embedder.
func (h *Hash) Name() string { return fmt.Sprintf("hash:%d", h.dim) }

// Embed implements model.Embedder.
func (h *Hash) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out[i] = h.vector(t)
	}
	return out, nil
}

func (h *Hash) vector(text string) []float32 {
	v := make([]float32, h.dim)
	for _, w := range words(text) {
		h.add(v, "w:"+w, 1)
		r := []rune("#" + w + "#")
		for i := 0; i+3 <= len(r); i++ {
			h.add(v, "t:"+string(r[i:i+3]), 0.5)
		}
	}
	return Normalize(v)
}

// add hashes the feature to a bucket and a sign (signed hashing keeps
// collisions from all pushing the same way).
func (h *Hash) add(v []float32, feature string, weight float32) {
	f := fnv.New64a()
	f.Write([]byte(feature))
	x := f.Sum64()
	i := int(x % uint64(h.dim))
	if x>>63 == 1 {
		weight = -weight
	}
	v[i] += weight
}

// words splits text into lower-case runs of letters and digits; stop words of
// one or two letters are dropped as they carry little meaning.
func words(text string) []string {
	fs := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fs[:0]
	for _, w := range fs {
		if len([]rune(w)) > 2 || !isLatin(w) {
			out = append(out, w)
		}
	}
	return out
}

func isLatin(w string) bool {
	for _, r := range w {
		if r > unicode.MaxLatin1 {
			return false
		}
	}
	return true
}
