package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A server that cannot be reached opens the breaker: the next calls fail at
// once with ErrUnavailable, without a request, until the pause is over; the
// pause doubles while it stays down, and a success closes it. Each change is
// logged once.
func TestBreaker(t *testing.T) {
	var down atomic.Bool
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if down.Load() { // drop the connection, as a host going away does
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
			return
		}
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		var resp response
		resp.Data = make([]struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}, len(req.Input))
		for i := range req.Input {
			resp.Data[i].Index, resp.Data[i].Embedding = i, []float32{1, 0}
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()
	var mu sync.Mutex
	var logs []string
	logf := func(f string, a ...any) { mu.Lock(); logs = append(logs, fmt.Sprintf(f, a...)); mu.Unlock() }
	e := NewHTTP(srv.URL, "m", "", nil, WithBreaker(40*time.Millisecond, 70*time.Millisecond), WithLogf(logf)).(*HTTP)
	ctx := context.Background()

	down.Store(true)
	if _, err := e.Embed(ctx, []string{"x"}); !errors.Is(err, ErrUnavailable) || calls.Load() != 1 {
		t.Fatalf("down: %v after %d calls (no retry wanted)", err, calls.Load())
	}
	start := time.Now()
	if _, err := e.Embed(ctx, []string{"x"}); !errors.Is(err, ErrUnavailable) || calls.Load() != 1 || time.Since(start) > 20*time.Millisecond {
		t.Fatalf("open breaker: %v, %d calls, took %s", err, calls.Load(), time.Since(start))
	}
	time.Sleep(45 * time.Millisecond)
	if _, err := e.Embed(ctx, []string{"x"}); !errors.Is(err, ErrUnavailable) || calls.Load() != 2 {
		t.Fatalf("probe: %v, %d calls", err, calls.Load())
	}
	e.mu.Lock()
	pause := e.pause
	e.mu.Unlock()
	if pause != 70*time.Millisecond { // doubled, capped
		t.Fatalf("pause %s", pause)
	}

	down.Store(false)
	time.Sleep(75 * time.Millisecond)
	if _, err := e.Embed(ctx, []string{"x"}); err != nil || calls.Load() != 3 {
		t.Fatalf("back: %v, %d calls", err, calls.Load())
	}
	if _, err := e.Embed(ctx, []string{"x"}); err != nil || calls.Load() != 4 {
		t.Fatalf("closed: %v, %d calls", err, calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 2 || !strings.Contains(logs[0], "down") || !strings.Contains(logs[1], "back up") {
		t.Fatalf("logs %q", logs)
	}
}

// A server that refuses connections fails fast, well under the client's
// timeout.
func TestUnreachableFailsFast(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there now
	e := NewHTTP(url, "m", "", &http.Client{Timeout: time.Hour}, WithLogf(func(string, ...any) {}))
	start := time.Now()
	if _, err := e.Embed(context.Background(), []string{"x"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > DialTimeout+time.Second {
		t.Fatalf("took %s", d)
	}
}
