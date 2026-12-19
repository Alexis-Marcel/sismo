package wake

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The magic packet is six 0xFF bytes then the MAC sixteen times, and it
// reaches a UDP listener.
func TestMagicPacket(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	w, err := New(Options{MAC: "00:11:22:aa:bb:cc", Broadcast: pc.LocalAddr().String()})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Wake(context.Background()); err != nil {
		t.Fatal(err)
	}
	pc.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 200)
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte{0xFF}, 6)
	for range 16 {
		want = append(want, 0x00, 0x11, 0x22, 0xaa, 0xbb, 0xcc)
	}
	if n != 102 || !bytes.Equal(buf[:n], want) {
		t.Fatalf("packet % x", buf[:n])
	}
	if _, err := New(Options{MAC: "nope"}); err == nil {
		t.Fatal("bad MAC accepted")
	}
	if _, err := New(Options{}); err == nil {
		t.Fatal("no way to wake accepted")
	}
}

// The hook is a POST with the bearer token; a failure says its status, not
// the URL.
func TestHook(t *testing.T) {
	var mu sync.Mutex
	var got []string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(status)
	}))
	defer srv.Close()
	w, err := New(Options{URL: srv.URL + "/api/webhook/secret-id", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Wake(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "POST Bearer tok" {
		t.Fatalf("requests %q", got)
	}
	status = http.StatusBadGateway
	if err := w.Wake(context.Background()); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("error %v", err)
	}
	srv.Close()
	if err := w.Wake(context.Background()); err == nil || strings.Contains(err.Error(), "secret-id") {
		t.Fatalf("down: %v", err)
	}
}

// clock is a fake time.
type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func (c *clock) at(h, m int) *clock  { c.t = time.Date(2026, 12, 18, h, m, 0, 0, time.UTC); return c }
func newPolicy(t *testing.T, c *clock, at string, state func() (int, bool)) (*Waker, *int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	times, err := ParseTimes(at)
	if err != nil {
		t.Fatal(err)
	}
	sent := new(int)
	w, err := New(Options{URL: srv.URL, At: times, Location: time.UTC, State: state, Now: c.now, Logf: func(string, ...any) { *sent++ }})
	if err != nil {
		t.Fatal(err)
	}
	return w, sent
}

// The queue wakes the machine once it holds 2000 articles and the embedder
// is unavailable, at most once in 3 hours.
func TestQueuePolicy(t *testing.T) {
	c := (&clock{}).at(9, 0)
	queued, down := 1999, true
	w, _ := newPolicy(t, c, "", func() (int, bool) { return queued, down })
	ctx := context.Background()
	if r := w.Check(ctx); r != "" {
		t.Fatalf("under the threshold: %q", r)
	}
	queued = 2000
	down = false
	if r := w.Check(ctx); r != "" {
		t.Fatalf("embedder up: %q", r)
	}
	down = true
	if r := w.Check(ctx); r != "queue 2000" {
		t.Fatalf("due: %q", r)
	}
	if l := w.Last(); l.Reason != "queue 2000" || l.Result != "ok" || !l.At.Equal(c.t) {
		t.Fatalf("last %+v", l)
	}
	c.add(2 * time.Hour)
	if r := w.Check(ctx); r != "" {
		t.Fatalf("rate limit: %q", r)
	}
	c.add(time.Hour)
	if r := w.Check(ctx); r == "" {
		t.Fatal("after 3 hours: not woken")
	}
}

// Fixed times wake the machine once each, whatever the queue; a time already
// past when sismo starts does not.
func TestFixedTimes(t *testing.T) {
	c := (&clock{}).at(6, 30)
	w, _ := newPolicy(t, c, "06:00, 12:00", func() (int, bool) { return 0, false })
	ctx := context.Background()
	if r := w.Check(ctx); r != "" {
		t.Fatalf("at start: %q", r)
	}
	c.at(11, 59)
	if r := w.Check(ctx); r != "" {
		t.Fatalf("before noon: %q", r)
	}
	c.at(12, 0)
	if r := w.Check(ctx); r != "at 12:00" {
		t.Fatalf("noon: %q", r)
	}
	c.add(time.Minute)
	if r := w.Check(ctx); r != "" {
		t.Fatalf("twice: %q", r)
	}
	c.add(18*time.Hour + 30*time.Minute) // 06:31 the next day, after a long check gap
	if r := w.Check(ctx); r != "at 06:00" {
		t.Fatalf("next morning: %q", r)
	}
	if _, err := ParseTimes("6h"); err == nil {
		t.Fatal("bad time accepted")
	}
}
