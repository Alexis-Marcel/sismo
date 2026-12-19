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
	quake := []model.Article{
		{Title: "Séisme de magnitude 7 au large du Japon", Source: "lemonde.fr", Country: "FR", Lang: "fr", URL: "https://lemonde.fr/1"},
		{Title: "日本沖でM7の地震", Source: "nhk.or.jp", Country: "JP", Lang: "ja", URL: "https://nhk.or.jp/1"},
		{Title: "Strong quake hits off Japan's coast", Source: "reuters.com", Country: "US", Lang: "en", URL: "https://reuters.com/1"},
	}
	others := []model.Article{
		{Title: "Apple unveils new iPhone", Source: "theverge.com", Country: "US", Lang: "en", URL: "https://theverge.com/1"},
		{Title: "Magnitude 6 earthquake strikes Turkey", Source: "bbc.co.uk", Country: "GB", Lang: "en", URL: "https://bbc.co.uk/1"},
	}
	// Every arrival order of the quake headlines must give one event.
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		st := newTestStore(t)
		c := New(st, emb, Options{})
		in := []model.Article{quake[order[0]], quake[order[1]], quake[order[2]], others[0], others[1]}
		for i := range in {
			in[i].Published = time.Now()
		}
		arts, _ := st.AddArticles(context.Background(), in)
		if _, _, err := c.Add(context.Background(), arts); err != nil {
			t.Fatal(err)
		}
		ev := func(i int) int64 { return st.eventOf(t, arts[i].Title) }
		for i := range arts {
			e := st.event(t, ev(i))
			t.Logf("%v: event %d %q topic %s articles %d langs %v score %.2f", order, e.ID, e.Title, e.Topic, e.Articles, e.Langs, e.Score)
		}
		if ev(0) != ev(1) || ev(1) != ev(2) {
			t.Errorf("order %v: the quake is split: events %d %d %d", order, ev(0), ev(1), ev(2))
		}
		if ev(3) == ev(0) || ev(4) == ev(0) || ev(3) == ev(4) {
			t.Errorf("order %v: different stories merged: %d %d %d", order, ev(0), ev(3), ev(4))
		}
	}
}
