// Command clustereval re-clusters the articles of a sismo database offline
// and prints the top events, to judge a change of the clusterer on real data.
//
// It reads the articles of -db (never writes to it), replays them in their
// fetch order, one batch per fetch minute (at most -batch articles), through a
// new clusterer saving into
// a throwaway database, and prints the -top events by score. Embeddings come
// from an OpenAI-compatible endpoint (Ollama) and are cached in -cache, so a
// second run with the same texts costs nothing.
//
//	go run ./internal/cluster/cmd/clustereval -db run/sismo.db \
//	    -url http://localhost:11436 -model sismo-embed -last 3000
package main

import (
	"context"
	"database/sql"
	"encoding/gob"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/cluster"
	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
	_ "modernc.org/sqlite"
)

// opts are the clusterer options the flags set.
var opts cluster.Options

// batchSize is the -batch flag.
var batchSize int

func main() {
	dbPath := flag.String("db", "", "sismo database to read the articles from (read only)")
	url := flag.String("url", "http://localhost:11434", "embedding endpoint")
	name := flag.String("model", "", "embedding model")
	cache := flag.String("cache", "clustereval.cache", "embedding cache file")
	last := flag.Int("last", 0, "only the most recently fetched articles (0: all)")
	top := flag.Int("top", 25, "events to print")
	members := flag.Int("members", 0, "also print the articles of the first n events")
	flag.IntVar(&batchSize, "batch", 0, "articles per batch (0: one batch per fetch minute)")
	flag.Float64Var(&opts.Threshold, "threshold", 0, "cluster.Options.Threshold (0: default)")
	flag.Float64Var(&opts.MergeThreshold, "merge", 0, "cluster.Options.MergeThreshold (0: default)")
	flag.Float64Var(&opts.SeedSlack, "slack", 0, "cluster.Options.SeedSlack (0: default)")
	flag.Float64Var(&opts.SameLangBar, "langbar", 0, "cluster.Options.SameLangBar (0: default)")
	flag.Parse()
	if *dbPath == "" || *name == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *dbPath, *url, *name, *cache, *last, *top, *members); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, dbPath, url, name, cachePath string, last, top, members int) error {
	arts, err := readArticles(dbPath, last)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "clustereval")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	st, err := store.Open(filepath.Join(tmp, "eval.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	emb := &cached{Embedder: embed.NewHTTP(url, name, "", nil), path: cachePath}
	emb.load()
	defer emb.save()
	var now time.Time
	opts.Now = func() time.Time { return now }
	c := cluster.New(st, emb, opts)

	// One batch per fetch minute, as the engine clusters what each fetch brings.
	for len(arts) > 0 {
		n := 1
		for n < len(arts) && arts[n].Fetched.Sub(arts[0].Fetched) < time.Minute && (batchSize <= 0 || n < batchSize) {
			n++
		}
		batch := arts[:n]
		arts = arts[n:]
		now = batch[n-1].Fetched
		stored, err := st.AddArticles(ctx, batch)
		if err != nil {
			return err
		}
		if _, _, err := c.Add(ctx, stored); err != nil {
			return err
		}
	}
	if _, err := c.Refresh(ctx); err != nil {
		return err
	}
	evs, err := st.Events(ctx, model.EventQuery{Since: now.Add(-48 * time.Hour), Limit: top})
	if err != nil {
		return err
	}
	var multi, total int
	if all, err := st.Events(ctx, model.EventQuery{Since: now.Add(-48 * time.Hour), Limit: 1 << 30}); err == nil {
		for _, e := range all {
			total++
			if e.Articles >= 2 {
				multi++
			}
		}
	}
	fmt.Printf("%d events, %d of two articles or more\n", total, multi)
	fmt.Printf("%-3s %5s %4s %4s %4s %4s %4s  %-11s %s\n", "#", "SCORE", "ART", "SRC", "CTRY", "LANG", "COH", "TOPIC", "TITLE")
	for i, e := range evs {
		t := []rune(e.Title)
		if len(t) > 90 {
			t = append(t[:89], '…')
		}
		coh, _ := c.Cohesion(e.ID)
		fmt.Printf("%-3d %5.1f %4d %4d %4d %4d %4.2f  %-11s %s\n", i+1, e.Score, e.Articles, e.Sources, len(e.Countries), len(e.Langs), coh, e.Topic, string(t))
	}
	// The closest other top event, to spot one story split in two.
	cens := make([][]float32, len(evs))
	for i, e := range evs {
		full, _, err := st.Event(ctx, e.ID)
		if err != nil {
			return err
		}
		cens[i] = full.Centroid
	}
	fmt.Println("\nclosest pairs (centroid cosine):")
	for i := range evs {
		best, bj := -1.0, -1
		for j := range evs {
			if j != i {
				if s := embed.Cosine(cens[i], cens[j]); s > best {
					best, bj = s, j
				}
			}
		}
		if bj > i || best < 0.5 {
			continue
		}
		fmt.Printf("  #%d ~ #%d  %.2f\n", bj+1, i+1, best)
	}
	for i, e := range evs[:min(members, len(evs))] {
		_, arts, err := st.Event(ctx, e.ID)
		if err != nil {
			return err
		}
		fmt.Printf("\n#%d %s\n", i+1, e.Title)
		for _, a := range arts {
			fmt.Printf("  %-2s %-20s %s\n", a.Lang, a.Source, a.Title)
		}
	}
	return nil
}

// readArticles returns the articles of a sismo database, the earliest fetched
// first, without their store ID or event.
func readArticles(path string, last int) ([]model.Article, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	q := `SELECT url, title, summary, source, country, lang, origin, topics, places, published, fetched FROM articles ORDER BY fetched DESC, id DESC`
	if last > 0 {
		q += fmt.Sprintf(" LIMIT %d", last)
	}
	rows, err := db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Article
	for rows.Next() {
		var a model.Article
		var topics, places string
		var pub, fet int64
		if err := rows.Scan(&a.URL, &a.Title, &a.Summary, &a.Source, &a.Country, &a.Lang, &a.Origin, &topics, &places, &pub, &fet); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(topics), &a.Topics)
		_ = json.Unmarshal([]byte(places), &a.Places)
		a.Published, a.Fetched = time.UnixMilli(pub).UTC(), time.UnixMilli(fet).UTC()
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Fetched.Before(out[j].Fetched) })
	return out, rows.Err()
}

// cached is an embedder that remembers the vectors of the texts it has seen.
type cached struct {
	model.Embedder
	path string
	m    map[string][]float32
}

func (c *cached) load() {
	c.m = map[string][]float32{}
	f, err := os.Open(c.path)
	if err != nil {
		return
	}
	defer f.Close()
	_ = gob.NewDecoder(f).Decode(&c.m)
}

func (c *cached) save() {
	f, err := os.Create(c.path)
	if err != nil {
		log.Print(err)
		return
	}
	defer f.Close()
	if err := gob.NewEncoder(f).Encode(c.m); err != nil {
		log.Print(err)
	}
}

func (c *cached) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	var miss []string
	for _, t := range texts {
		if _, ok := c.m[t]; !ok {
			miss = append(miss, t)
		}
	}
	if len(miss) > 0 {
		fmt.Fprintf(os.Stderr, "embedding %d texts\n", len(miss))
		vs, err := c.Embedder.Embed(ctx, miss)
		if err != nil {
			return nil, err
		}
		if len(vs) != len(miss) {
			return nil, errors.New("clustereval: wrong number of vectors")
		}
		for i, t := range miss {
			c.m[t] = vs[i]
		}
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = c.m[strings.Clone(t)]
	}
	return out, nil
}
