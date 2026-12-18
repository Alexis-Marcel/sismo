package cluster

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Alexis-Marcel/sismo/internal/embed"
)

func TestSpaceCentresAndPersists(t *testing.T) {
	var sp space
	for i := range meanMin {
		lang := "en"
		if i%2 == 0 {
			lang = "fr"
		}
		sp.add(embed.Normalize([]float32{1, float32(i%7) / 10, 0}), lang)
	}
	sp.update()
	v := embed.Normalize([]float32{1, 0.3, 0})
	if c := sp.center(v, "en"); embed.Cosine(c, v) > 0.9 {
		t.Errorf("not centred: %v", c)
	}
	if !sp.generic(v) {
		t.Error("a vector along the mean should be generic")
	}
	if sp.generic([]float32{0, 0, 1}) {
		t.Error("an orthogonal vector is not generic")
	}

	path := filepath.Join(t.TempDir(), "means.json")
	if err := sp.save(path); err != nil {
		t.Fatal(err)
	}
	var got space
	if err := got.load(path); err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"en", "fr", "de"} {
		if a, b := sp.center(v, l), got.center(v, l); !slices.Equal(a, b) {
			t.Errorf("%s: centred %v after reload, %v before", l, b, a)
		}
	}
	var none space
	if err := none.load(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Errorf("missing file: %v", err)
	}
}
