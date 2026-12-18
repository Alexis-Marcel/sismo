package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func do(t *testing.T, h http.Handler, method, path string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.RemoteAddr = "192.0.2.1:1234"
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func get(t *testing.T, h http.Handler, path string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, h, http.MethodGet, path, hdr...)
}

func publicOptions(st model.Store) Options {
	return Options{Store: st, Token: "s3cret", Public: true, Now: func() time.Time { return now }}
}

func publicHandler(st model.Store) http.Handler { return Handler(publicOptions(st)) }

// Public mode: the page and GET /api/* need no token, and are cacheable.
func TestPublicOpenAndCached(t *testing.T) {
	h := publicHandler(&fakeStore{})
	for path, cc := range map[string]string{
		"/":            "public, max-age=300",
		"/api/events":  "public, max-age=30",
		"/api/event/7": "public, max-age=30",
	} {
		w := get(t, h, path)
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); got != cc {
			t.Fatal(path, got)
		}
	}
	// private mode still wants the token, and does not cache
	priv := Handler(Options{Store: &fakeStore{}, Token: "s3cret", Now: func() time.Time { return now }})
	if w := get(t, priv, "/api/events"); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	if w := get(t, priv, "/api/events", "Authorization", "Bearer s3cret"); w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header().Get("Cache-Control"))
	}
}

// Public mode opens only reads: writes and the profiles (personal) need the
// token, 403 without it. The owner still logs in with /?token=.
func TestPublicKeepsWritesAndProfilesPrivate(t *testing.T) {
	stub := http.NewServeMux()
	ok := func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }
	stub.HandleFunc("GET /api/profiles", ok)
	stub.HandleFunc("PUT /api/profiles/{name}", ok)
	stub.HandleFunc("DELETE /api/profiles/{name}", ok)
	stub.HandleFunc("GET /api/brief", ok)
	o := publicOptions(&fakeStore{})
	h := o.public(stub)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/profiles"},
		{http.MethodPut, "/api/profiles/sam"},
		{http.MethodDelete, "/api/profiles/sam"},
		{http.MethodPost, "/api/events"},
	} {
		if w := do(t, h, c.method, c.path); w.Code != http.StatusForbidden {
			t.Fatal(c, w.Code)
		}
		if w := do(t, h, c.method, c.path, "Authorization", "Bearer s3cret"); w.Code == http.StatusForbidden {
			t.Fatal(c, "refused with the token")
		}
		if w := do(t, h, c.method, c.path, "Cookie", cookieName+"=s3cret"); w.Code == http.StatusForbidden {
			t.Fatal(c, "refused with the cookie")
		}
		if w := do(t, h, c.method, c.path, "Authorization", "Bearer wrong"); w.Code != http.StatusForbidden {
			t.Fatal(c, "wrong token let in")
		}
	}
	if w := get(t, h, "/api/brief?profile=sam"); w.Code != 200 {
		t.Fatal("brief", w.Code)
	}
	w := get(t, h, "/?token=s3cret")
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Set-Cookie"), cookieName) {
		t.Fatal("login", w.Code)
	}
}

// Past 60 requests a minute an address gets 429 with Retry-After; another
// address is not affected.
func TestPublicRateLimit(t *testing.T) {
	h := publicHandler(&fakeStore{})
	for i := range apiPerMinute {
		if w := get(t, h, "/api/events"); w.Code != 200 {
			t.Fatal(i, w.Code)
		}
	}
	w := get(t, h, "/api/events")
	if w.Code != http.StatusTooManyRequests {
		t.Fatal(w.Code)
	}
	if s, _ := strconv.Atoi(w.Header().Get("Retry-After")); s < 1 {
		t.Fatal("Retry-After", w.Header().Get("Retry-After"))
	}
	r := httptest.NewRequest(http.MethodGet, "/api/events", nil)
	r.RemoteAddr = "192.0.2.2:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("other address", w.Code)
	}
	// static files are not limited
	if w := get(t, h, "/"); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

// The live check (it reaches YouTube) has its own, harder limit.
func TestPublicLiveLimit(t *testing.T) {
	h := publicHandler(&fakeStore{})
	for range livePerMinute {
		if w := get(t, h, "/api/live/999"); w.Code == http.StatusTooManyRequests {
			t.Fatal("limited too early")
		}
	}
	if w := get(t, h, "/api/live/999"); w.Code != http.StatusTooManyRequests {
		t.Fatal(w.Code)
	}
}

// Forwarded addresses count only behind a trusted proxy.
func TestClientIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.9, 203.0.113.5")
	if ip := clientIP(r, false); ip != "192.0.2.1" {
		t.Fatal(ip)
	}
	if ip := clientIP(r, true); ip != "203.0.113.5" {
		t.Fatal(ip)
	}
	r.Header.Set("CF-Connecting-IP", "203.0.113.7")
	if ip := clientIP(r, true); ip != "203.0.113.7" {
		t.Fatal(ip)
	}
	r.Header.Set("CF-Connecting-IP", "not an ip")
	if ip := clientIP(r, true); ip != "203.0.113.5" {
		t.Fatal(ip)
	}
}

// The bucket refills with time, and the map never holds more than max
// clients.
func TestLimiter(t *testing.T) {
	at := now
	l := newLimiter(6, 3, func() time.Time { return at })
	for range 6 {
		if _, ok := l.allow("a"); !ok {
			t.Fatal("refused within burst")
		}
	}
	wait, ok := l.allow("a")
	if ok || wait != 10*time.Second {
		t.Fatal(wait, ok)
	}
	at = at.Add(10 * time.Second)
	if _, ok := l.allow("a"); !ok {
		t.Fatal("not refilled")
	}
	for i := range 10 {
		l.allow(strconv.Itoa(i))
		if len(l.buckets) > 3 {
			t.Fatal(len(l.buckets))
		}
	}
}

// ?limit= is capped in public mode.
func TestPublicCapsLimit(t *testing.T) {
	st := &fakeStore{}
	h := publicHandler(st)
	if w := get(t, h, "/api/events?limit=500"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if st.got.Limit != PublicMaxLimit {
		t.Fatal(st.got.Limit)
	}
}

// summaryStore's articles carry a summary the public page must not show.
type summaryStore struct{ fakeStore }

const secretSummary = "full text of the article"

func (s *summaryStore) Event(ctx context.Context, id int64) (model.Event, []model.Article, error) {
	e, arts, err := s.fakeStore.Event(ctx, id)
	for i := range arts {
		arts[i].Summary = secretSummary
	}
	return e, arts, err
}

// No public /api answer carries an article's summary, nor anything about
// watches.
func TestPublicNoSummaryNoWatches(t *testing.T) {
	h := publicHandler(&summaryStore{})
	w := get(t, h, "/api/event/7")
	body, _ := io.ReadAll(w.Body)
	if w.Code != 200 || strings.Contains(string(body), secretSummary) || strings.Contains(string(body), "summary") {
		t.Fatal(w.Code, string(body))
	}
	for _, p := range []string{"/api/watches", "/api/watch", "/api/watch/1"} {
		if w := get(t, h, p); w.Code != http.StatusNotFound {
			t.Fatal(p, w.Code)
		}
	}
}

// /robots.txt welcomes crawlers but not the API, or none when told to.
func TestRobots(t *testing.T) {
	w := get(t, publicHandler(&fakeStore{}), "/robots.txt")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Allow: /\n") {
		t.Fatal(w.Code, w.Body.String())
	}
	h := Handler(Options{Store: &fakeStore{}, Token: "s3cret", NoRobots: true})
	w = get(t, h, "/robots.txt") // no token needed
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Disallow: /\n") {
		t.Fatal(w.Code, w.Body.String())
	}
}

// An error is never cached for everyone.
func TestPublicErrorNotCached(t *testing.T) {
	rec := httptest.NewRecorder()
	h := &cacheOK{ResponseWriter: rec, value: "public, max-age=30"}
	http.Error(h, "no such event", http.StatusNotFound)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control %q on a 404", got)
	}
}
