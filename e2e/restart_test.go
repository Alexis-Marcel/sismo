package e2e

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

// TestRestart runs sismo, stops it, starts it again on the same database with
// fresh sources that read everything again: nothing is stored twice and new
// articles join the events of the first run.
func TestRestart(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	db := filepath.Join(t.TempDir(), "sismo.db")

	s := start(t, w, db)
	s.eng.Once(ctx)
	articles := count(t, db, "SELECT count(*) FROM articles")
	events := count(t, db, "SELECT count(*) FROM events")
	port := count(t, db, "SELECT event_id FROM articles WHERE url = 'https://wire.example.org/port-strike'")
	before := ids(t, db)
	if err := s.st.Close(); err != nil {
		t.Fatal(err)
	}

	// Same fixtures again, through new sources with no memory of the first run.
	s = start(t, w, db)
	defer s.st.Close()
	s.eng.Once(ctx)
	if n := count(t, db, "SELECT count(*) FROM articles"); n != articles {
		t.Errorf("articles after the same fixtures again: %d, want %d", n, articles)
	}
	if n := count(t, db, "SELECT count(*) FROM events"); n != events {
		t.Errorf("events after the same fixtures again: %d, want %d", n, events)
	}
	if st := s.eng.Status(); st.New != 0 {
		t.Errorf("second run stored %d articles", st.New)
	}

	// A new outlet repeats the port strike: it joins the first run's event.
	w.setPhase(3)
	s.eng.Once(ctx)
	if n := count(t, db, "SELECT count(*) FROM articles"); n != articles+1 {
		t.Errorf("articles after one new: %d, want %d", n, articles+1)
	}
	if n := count(t, db, "SELECT count(*) FROM events"); n != events {
		t.Errorf("a new event for a known story: %d events, want %d", n, events)
	}
	if id := count(t, db, "SELECT event_id FROM articles WHERE url = 'https://late.example.org/port'"); id != port {
		t.Errorf("the late article went to event %d, the story is %d", id, port)
	}
	e, _, err := s.st.Event(ctx, int64(port))
	if err != nil {
		t.Fatal(err)
	}
	if e.Sources != 3 || e.Articles != 3 || !slices.Equal(e.Countries, []string{"DE", "FR", "US"}) {
		t.Errorf("event after restart: %d sources, %d articles, %v", e.Sources, e.Articles, e.Countries)
	}
	if after := ids(t, db); !slices.Equal(after, before) {
		t.Errorf("event ids changed across the restart")
	}
}

// ids lists the event ids.
func ids(t *testing.T, db string) []int64 {
	t.Helper()
	d, err := sql.Open("sqlite", "file:"+db)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	rows, err := d.Query("SELECT id FROM events ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out
}
