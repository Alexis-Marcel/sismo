package e2e

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A watch hears the stories the engine clusters, through the real SQLite
// store whose cluster writes are batched: matching runs after the batch's
// commit, so it can write its matches without waiting on the batch's lock.
func TestWatchThroughBatchedStore(t *testing.T) {
	w := newWorld(t)
	db := filepath.Join(t.TempDir(), "sismo.db")
	s := start(t, w, db)
	defer s.st.Close()
	cs := s.client(t, nil)

	var added map[string]any
	call(t, cs, "world_watch", map[string]any{"action": "add", "name": "port", "query": "strike", "min_sources": 1}, &added)

	done := make(chan struct{})
	go func() { s.eng.Once(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the fetch did not end: watch matching is stuck on the store's batch")
	}
	if n := count(t, db, "SELECT count(*) FROM watch_matches WHERE watch = 'port'"); n == 0 {
		t.Fatal("the watch matched nothing")
	}
}
