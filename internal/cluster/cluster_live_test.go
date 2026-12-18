package cluster

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

// TestClusterLive is the acceptance test: one quake told in three languages
// is one event, an iPhone launch and another quake are others.
// SISMO_LIVE=1 SISMO_EMBED_URL=http://localhost:11434
// SISMO_EMBED_MODEL=paraphrase-multilingual go test -run Live -v ./internal/cluster
func TestClusterLive(t *testing.T) {
	url, name := os.Getenv("SISMO_EMBED_URL"), os.Getenv("SISMO_EMBED_MODEL")
	if os.Getenv("SISMO_LIVE") != "1" || url == "" || name == "" {
		t.Skip("set SISMO_LIVE=1, SISMO_EMBED_URL and SISMO_EMBED_MODEL")
	}
	emb := embed.NewHTTP(url, name, os.Getenv("SISMO_EMBED_KEY"), nil, embed.WithPrefix(os.Getenv("SISMO_EMBED_PREFIX")))
	st := newFakeStore()
	now := time.Now()
	c := New(st, emb, Options{})
	in := []model.Article{
		{Title: "Séisme de magnitude 7 au large du Japon", Source: "lemonde.fr", Country: "FR", Lang: "fr", URL: "https://lemonde.fr/1"},
		{Title: "日本沖でM7の地震", Source: "nhk.or.jp", Country: "JP", Lang: "ja", URL: "https://nhk.or.jp/1"},
		{Title: "Strong quake hits off Japan's coast", Source: "reuters.com", Country: "US", Lang: "en", URL: "https://reuters.com/1"},
		{Title: "Apple unveils new iPhone", Source: "theverge.com", Country: "US", Lang: "en", URL: "https://theverge.com/1"},
		{Title: "Magnitude 6 earthquake strikes Turkey", Source: "bbc.co.uk", Country: "GB", Lang: "en", URL: "https://bbc.co.uk/1"},
	}
	for i := range in {
		in[i].Published = now
	}
	arts, _ := st.AddArticles(context.Background(), in)
	if _, _, err := c.Add(context.Background(), arts); err != nil {
		t.Fatal(err)
	}
	ev := func(i int) int64 { return st.articles[arts[i].ID].EventID }
	for _, e := range st.events {
		t.Logf("event %d %q topic %s articles %d langs %v score %.2f", e.ID, e.Title, e.Topic, e.Articles, e.Langs, e.Score)
	}
	if ev(0) != ev(1) || ev(1) != ev(2) {
		t.Fatalf("the quake is split: events %d %d %d", ev(0), ev(1), ev(2))
	}
	if ev(3) == ev(0) || ev(4) == ev(0) || ev(3) == ev(4) {
		t.Fatalf("different stories merged: %d %d %d", ev(0), ev(3), ev(4))
	}
}
