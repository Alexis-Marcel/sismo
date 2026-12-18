package embed

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestHTTPLive embeds headlines with a real model and logs similarities and
// speed. SISMO_LIVE=1 SISMO_EMBED_URL=http://localhost:11434
// SISMO_EMBED_MODEL=paraphrase-multilingual go test -run Live -v ./internal/embed
func TestHTTPLive(t *testing.T) {
	url, model := os.Getenv("SISMO_EMBED_URL"), os.Getenv("SISMO_EMBED_MODEL")
	if os.Getenv("SISMO_LIVE") != "1" || url == "" || model == "" {
		t.Skip("set SISMO_LIVE=1, SISMO_EMBED_URL and SISMO_EMBED_MODEL")
	}
	e := NewHTTP(url, model, os.Getenv("SISMO_EMBED_KEY"), nil, WithPrefix(os.Getenv("SISMO_EMBED_PREFIX")))
	texts := []string{
		"Séisme de magnitude 7 au large du Japon", "日本沖でM7の地震", "Strong quake hits off Japan's coast",
		"Magnitude 6 earthquake strikes Turkey", "Apple unveils new iPhone", "Samsung unveils new Galaxy phone",
	}
	start := time.Now()
	vs, err := e.Embed(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d titles in %v", len(texts), time.Since(start))
	for i := range vs {
		for j := i + 1; j < len(vs); j++ {
			t.Logf("%.3f %s | %s", Cosine(vs[i], vs[j]), texts[i], texts[j])
		}
	}
	if same, diff := Cosine(vs[0], vs[2]), Cosine(vs[0], vs[4]); same <= diff {
		t.Fatalf("same story %.3f not above different story %.3f", same, diff)
	}
}
