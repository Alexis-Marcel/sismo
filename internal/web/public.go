package web

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Public mode serves the page and its GET /api/* routes to anyone, without
// the token, read-only: headlines, links and counts, never an article's
// summary. Writes (any method but GET) and the profiles stay behind the
// token: 403 without it. Every /api request is rate-limited per client address (the live
// channel check, which reaches YouTube, harder), its size capped, and its
// answer cacheable for a short while so a CDN in front absorbs the load.

// Public rates, per client address.
const (
	apiPerMinute  = 60 // GET /api/*
	livePerMinute = 6  // GET /api/live/*: each may fetch YouTube
	maxClients    = 10000
	// PublicMaxLimit caps ?limit= and ?per= in public mode.
	PublicMaxLimit = 100
)

// Cache lifetimes of public answers.
const (
	apiMaxAge    = 30 * time.Second
	staticMaxAge = 300 * time.Second
)

// public wraps the page's routes for public mode: rate limits, caps and cache
// headers. It replaces auth.
func (o Options) public(next http.Handler) http.Handler {
	login := o.auth(next) // GET /?token=... still sets the owner's cookie
	api := newLimiter(apiPerMinute, maxClients, o.Now)
	live := newLimiter(livePerMinute, maxClients, o.Now)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Get("token") != "" {
			login.ServeHTTP(w, r)
			return
		}
		if private(r) {
			if !o.hasToken(r) {
				http.Error(w, "forbidden: this needs the token", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r) // the owner's own request: neither limited nor cached
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", maxAge(staticMaxAge))
			next.ServeHTTP(w, r)
			return
		}
		l := api
		if strings.HasPrefix(r.URL.Path, "/api/live/") {
			l = live
		}
		if wait, ok := l.allow(clientIP(r, o.TrustProxy)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		capParams(r, PublicMaxLimit, "limit", "per")
		next.ServeHTTP(&cacheOK{ResponseWriter: w, value: maxAge(apiMaxAge)}, r)
	})
}

// private tells the requests public mode still keeps behind the token: any
// write, and the profiles (their names and interests are personal).
func private(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return true
	}
	return r.URL.Path == "/api/profiles" || strings.HasPrefix(r.URL.Path, "/api/profiles/")
}

// hasToken tells whether the request carries the token, as a bearer or as
// the page's cookie.
func (o Options) hasToken(r *http.Request) bool {
	if sameToken(bearer(r), o.Token) {
		return true
	}
	c, err := r.Cookie(cookieName)
	return err == nil && sameToken(c.Value, o.Token)
}

func maxAge(d time.Duration) string {
	return "public, max-age=" + strconv.Itoa(int(d.Seconds()))
}

// capParams lowers the named numeric query parameters to at most max.
func capParams(r *http.Request, max int, names ...string) {
	q := r.URL.Query()
	changed := false
	for _, n := range names {
		if v, err := strconv.Atoi(q.Get(n)); err == nil && v > max {
			q.Set(n, strconv.Itoa(max))
			changed = true
		}
	}
	if changed {
		r.URL.RawQuery = q.Encode()
	}
}

// clientIP is the address a request comes from: the connection's peer, or,
// behind a trusted proxy, CF-Connecting-IP, else the last X-Forwarded-For
// hop (the one the proxy added).
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); net.ParseIP(ip) != nil {
			return ip
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			hops := strings.Split(xff, ",")
			if ip := strings.TrimSpace(hops[len(hops)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiter is a token bucket per client, in memory, holding at most max
// clients: when full, the idle ones go first, then any.
type limiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	max     int
	now     func() time.Time
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newLimiter(perMinute, max int, now func() time.Time) *limiter {
	if now == nil {
		now = time.Now
	}
	return &limiter{rate: float64(perMinute) / 60, burst: float64(perMinute), max: max, now: now, buckets: map[string]*bucket{}}
}

// allow takes a token from key's bucket; when there is none, it says how
// long until there will be one.
func (l *limiter) allow(key string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.max {
			l.evict(now)
		}
		b = &bucket{tokens: l.burst, at: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	if b.tokens < 1 {
		return time.Duration((1 - b.tokens) / l.rate * float64(time.Second)), false
	}
	b.tokens--
	return 0, true
}

// evict drops the buckets full again (their clients are idle); if none is,
// one at random, so the map never grows past max.
func (l *limiter) evict(now time.Time) {
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.at).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
	for k := range l.buckets {
		if len(l.buckets) < l.max {
			return
		}
		delete(l.buckets, k)
	}
}

// robots serves /robots.txt: crawlers welcome unless deny.
func robots(deny bool) http.HandlerFunc {
	body := "User-agent: *\nAllow: /\nDisallow: /api/\n"
	if deny {
		body = "User-agent: *\nDisallow: /\n"
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", maxAge(staticMaxAge))
		w.Write([]byte(body))
	}
}

// cacheOK sets Cache-Control only on successful answers, so a CDN never keeps
// an error (a 500 or a 404 for an event about to appear) for everyone.
type cacheOK struct {
	http.ResponseWriter
	value string
	done  bool
}

func (c *cacheOK) WriteHeader(code int) {
	if !c.done {
		c.done = true
		h := c.Header()
		if code < 400 {
			h.Set("Cache-Control", c.value)
		} else {
			h.Set("Cache-Control", "no-store")
		}
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *cacheOK) Write(b []byte) (int, error) {
	if !c.done {
		c.WriteHeader(http.StatusOK)
	}
	return c.ResponseWriter.Write(b)
}
