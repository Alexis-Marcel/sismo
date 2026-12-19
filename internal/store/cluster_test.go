package store

import (
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func TestQuantise(t *testing.T) {
	v := []float32{0.5, -0.25, 0.125, 0, -0.5, 0.01}
	got := dequantise(quantise(v))
	if len(got) != len(v) {
		t.Fatalf("%d values, want %d", len(got), len(v))
	}
	for i := range v {
		if math.Abs(float64(got[i]-v[i])) > 0.5/127 {
			t.Fatalf("value %d: %v, want %v", i, got[i], v[i])
		}
	}
	if z := dequantise(quantise(make([]float32, 3))); len(z) != 3 || z[0] != 0 {
		t.Fatalf("zero vector: %v", z)
	}
}

func TestClusterState(t *testing.T) {
	s, _ := open(t)
	t0 := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	arts, err := s.AddArticles(ctx, []model.Article{
		art(1, "a.example.org", "one", t0.Add(time.Minute)),
		art(2, "b.example.org", "two", t0),
		art(3, "c.example.org", "three", t0.Add(2*time.Minute)),
	})
	if err != nil {
		t.Fatal(err)
	}
	e := model.Event{Title: "one", FirstSeen: t0, LastSeen: t0, Articles: 3, Sources: 3, Centroid: []float32{1, 0}}
	if err := s.SaveEvent(ctx, &e); err != nil {
		t.Fatal(err)
	}
	to := map[int64]int64{}
	var vs []Vector
	for i, a := range arts {
		to[a.ID] = e.ID
		if i < 2 {
			vs = append(vs, Vector{ArticleID: a.ID, Topic: "tech", Vec: []float32{float32(i), 1}})
		}
	}
	if err := s.AssignAll(ctx, to); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveVectors(ctx, vs); err != nil {
		t.Fatal(err)
	}
	// Members: those with a vector, the earliest published first.
	ms, err := s.Members(ctx, e.ID, 10)
	if err != nil || len(ms) != 2 || ms[0].ID != arts[1].ID || ms[0].Lang != "fr" {
		t.Fatalf("members %+v, %v", ms, err)
	}
	var votes, n int
	err = s.EachMember(ctx, e.ID, func(a model.Article, topic string) error {
		n++
		if topic == "tech" {
			votes++
		}
		return nil
	})
	if err != nil || n != 3 || votes != 2 {
		t.Fatalf("each member: %d articles, %d votes, %v", n, votes, err)
	}

	sk := make([]byte, 32)
	err = s.SaveIndex(ctx, []IndexEntry{{EventID: e.ID, LastSeen: t0, Articles: 3, Norm: 2.5, SeedID: arts[1].ID, SeedLang: "fr", Sketch: sk}})
	if err != nil {
		t.Fatal(err)
	}
	xs, err := s.Indexed(ctx, []int64{e.ID, 999})
	if err != nil || len(xs) != 1 || xs[0].Entry.Norm != 2.5 || len(xs[0].Event.Centroid) != 2 || xs[0].Entry.SeedLang != "fr" {
		t.Fatalf("indexed %+v, %v", xs, err)
	}
	var seen int
	if err := s.ScanIndex(ctx, t0, 1, func(int64, []byte) { seen++ }); err != nil || seen != 1 {
		t.Fatalf("scan saw %d, %v", seen, err)
	}
	if err := s.ScanIndex(ctx, t0, 4, func(int64, []byte) { seen++ }); err != nil || seen != 1 {
		t.Fatalf("scan of 4 articles or more saw %d, %v", seen-1, err)
	}

	// A merge moves the articles; the index forgets what leaves the window.
	other := model.Event{Title: "other", FirstSeen: t0, LastSeen: t0}
	if err := s.SaveEvent(ctx, &other); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveArticles(ctx, e.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, got, _ := s.Event(ctx, other.ID); len(got) != 3 {
		t.Fatalf("%d articles moved", len(got))
	}
	if err := s.PruneIndex(ctx, t0.Add(time.Minute), t0); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.IndexSize(ctx); n != 0 {
		t.Fatalf("%d indexed after the window", n)
	}
}

// A database of the previous schema opens: its articles and events stay, the
// clusterer's tables are added empty.
func TestMigrateToClusterState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:2] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 2;
		INSERT INTO articles (url, title, published, fetched) VALUES ('https://example.org/1', 'kept', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM articles`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d articles after the migration, %v", n, err)
	}
	if n, err := s.IndexSize(ctx); err != nil || n != 0 {
		t.Fatalf("index %d, %v", n, err)
	}
}
