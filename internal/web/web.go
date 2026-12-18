// Package web serves sismo's own page: the world's seismograph, a calm
// operations-room display of what the world is covering right now. The page
// (static files embedded in the binary, no CDN, no external request) shows a
// world map with each recent event placed on the country it is about, the top
// events ranked, an event's headlines grouped by outlet country, and a strip
// of the articles read per 15 minutes over the last day. It polls three small
// JSON endpoints, read-only on the store:
//
//	GET /api/events     the events of the last 24 hours, the highest score first
//	GET /api/event/{id} one event and its headlines, grouped by outlet country
//	GET /api/activity   articles published per 15 minutes over the last 24 hours
//
// When a token is set, every request needs it: as a bearer header, or as the
// cookie GET /?token=... sets once (then the page redirects to a clean URL).
package web

import (
	"cmp"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

//go:embed static
var static embed.FS

// Step is the width of one bar of the activity strip.
const Step = 15 * time.Minute

// Window is how far back the page looks.
const Window = 24 * time.Hour

const cookieName = "sismo_token"

// Pulse is the world's activity since a time.
type Pulse struct {
	Counts    []int // articles published in each step, the oldest first
	Events    int   // events seen
	Rising    int   // of which rising
	Countries int   // distinct outlet countries of the articles
}

// Activity measures the pulse since then, in steps of step.
type Activity interface {
	Activity(ctx context.Context, since time.Time, step time.Duration, steps int) (Pulse, error)
}

// Options are what the page reads from.
type Options struct {
	Store    model.Store
	Activity Activity // nil: the strip stays empty
	Token    string   // "" serves everyone
	Now      func() time.Time
}

// Handler serves the page on / and its JSON under /api/.
func Handler(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	files, _ := fs.Sub(static, "static")
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/events", o.events)
	mux.HandleFunc("GET /api/event/{id}", o.event)
	mux.HandleFunc("GET /api/activity", o.activity)
	return o.auth(mux)
}

// auth lets in a request carrying the token as a bearer or as the cookie;
// GET /?token=... sets the cookie and redirects to a URL without it.
func (o Options) auth(next http.Handler) http.Handler {
	if o.Token == "" {
		return next
	}
	ok := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(o.Token)) == 1 }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if t := r.URL.Query().Get("token"); t != "" && r.Method == http.MethodGet {
			if !ok(t) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
			http.SetCookie(w, &http.Cookie{
				Name: cookieName, Value: t, Path: "/", HttpOnly: true, Secure: secure,
				SameSite: http.SameSiteLaxMode, MaxAge: 365 * 24 * 3600,
			})
			q := r.URL.Query()
			q.Del("token")
			u := *r.URL
			u.RawQuery = q.Encode()
			http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
			return
		}
		if b, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found && ok(b) {
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(cookieName); err == nil && ok(c.Value) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("sismo: open this page once as /?token=<MCP_TOKEN>\n"))
	})
}

// eventJSON is an event as the page shows it.
type eventJSON struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Topic     string    `json:"topic"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Articles  int       `json:"articles"`
	Sources   int       `json:"sources"`
	Countries []string  `json:"countries"`
	Langs     []string  `json:"langs"`
	Places    []string  `json:"places"`
	Score     float64   `json:"score"`
	Velocity  float64   `json:"velocity"`
	Rising    bool      `json:"rising"`
}

func eventOf(e model.Event) eventJSON {
	return eventJSON{
		ID: e.ID, Title: e.Title, Topic: e.Topic, FirstSeen: e.FirstSeen, LastSeen: e.LastSeen,
		Articles: e.Articles, Sources: e.Sources, Countries: nonNil(e.Countries), Langs: nonNil(e.Langs),
		Places: nonNil(e.Places), Score: e.Score, Velocity: e.Velocity, Rising: e.Rising,
	}
}

// events serves ?topic= (any by default) and ?limit= (200, at most 500).
func (o Options) events(w http.ResponseWriter, r *http.Request) {
	topic := r.URL.Query().Get("topic")
	if topic != "" && !slices.Contains(model.Topics, topic) {
		http.Error(w, "unknown topic", http.StatusBadRequest)
		return
	}
	limit := 200
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			http.Error(w, "bad limit", http.StatusBadRequest)
			return
		}
		limit = min(n, 500)
	}
	now := o.Now()
	evs, err := o.Store.Events(r.Context(), model.EventQuery{Since: now.Add(-Window), Topic: topic, Limit: limit})
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]eventJSON, len(evs))
	for i, e := range evs {
		out[i] = eventOf(e)
	}
	send(w, map[string]any{"now": now.UTC(), "topics": model.Topics, "events": out})
}

// headline is one article of an event.
type headline struct {
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Outlet    string    `json:"outlet"`
	Lang      string    `json:"lang"`
	Published time.Time `json:"published"`
}

// group is an event's articles from outlets of one country.
type group struct {
	Country   string     `json:"country"` // "" when unknown
	Outlets   int        `json:"outlets"`
	Headlines []headline `json:"headlines"`
}

// maxPerCountry bounds the headlines a group shows.
const maxPerCountry = 8

func (o Options) event(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	e, arts, err := o.Store.Event(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "no such event", http.StatusNotFound)
			return
		}
		fail(w, err)
		return
	}
	send(w, map[string]any{"event": eventOf(e), "groups": groups(arts)})
}

// groups sorts the articles by outlet country, the most covering country
// first and unknown last; within a country one headline per outlet comes
// before the second of any, the newest first.
func groups(arts []model.Article) []group {
	idx := map[string][]model.Article{}
	for _, a := range arts {
		idx[a.Country] = append(idx[a.Country], a)
	}
	keys := make([]string, 0, len(idx))
	for k := range idx {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if (a == "") != (b == "") {
			if a == "" {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(len(idx[b]), len(idx[a])), strings.Compare(a, b))
	})
	out := make([]group, 0, len(keys))
	for _, k := range keys {
		list := slices.Clone(idx[k])
		slices.SortStableFunc(list, func(a, b model.Article) int { return b.Published.Compare(a.Published) })
		seen := map[string]bool{}
		var first, rest []model.Article
		for _, a := range list {
			if seen[a.Source] {
				rest = append(rest, a)
				continue
			}
			seen[a.Source] = true
			first = append(first, a)
		}
		g := group{Country: k, Outlets: len(seen), Headlines: []headline{}}
		for _, a := range append(first, rest...) {
			if len(g.Headlines) == maxPerCountry {
				break
			}
			g.Headlines = append(g.Headlines, headline{Title: a.Title, URL: a.URL, Outlet: a.Source, Lang: a.Lang, Published: a.Published})
		}
		out = append(out, g)
	}
	return out
}

func (o Options) activity(w http.ResponseWriter, r *http.Request) {
	steps := int(Window / Step)
	// the strip ends with the step in progress
	end := o.Now().UTC().Truncate(Step).Add(Step)
	since := end.Add(-Window)
	var p Pulse
	if o.Activity != nil {
		var err error
		if p, err = o.Activity.Activity(r.Context(), since, Step, steps); err != nil {
			fail(w, err)
			return
		}
	}
	counts := make([]int, steps)
	copy(counts, p.Counts)
	send(w, map[string]any{
		"since": since, "step_minutes": int(Step / time.Minute), "counts": counts,
		"events": p.Events, "rising": p.Rising, "countries": p.Countries,
	})
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	log.Printf("web: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
