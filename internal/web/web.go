// Package web serves sismo's own page: the world's seismograph, a calm
// operations-room display of what the world is covering right now. The page
// (static files embedded in the binary, no CDN; the browser reaches out only
// when the user clicks "Watch live") shows a world map with each recent event
// placed on the country it is about, the top events ranked, the storylines
// followed over days with their timeline, an event's headlines grouped by
// outlet country with the best live TV channel to watch it on, and a strip of
// the articles read per 15 minutes over the last day. It reads small JSON
// endpoints, read-only on the store:
//
//	GET /api/events     the events of the last 24 hours, the highest score first
//	GET /api/event/{id} one event and its headlines, grouped by outlet country
//	GET /api/activity   articles published per 15 minutes over the last 24 hours
//	GET /api/stories    the storylines of the last 7 days, the most active first
//	GET /api/story/{id} one storyline and its timeline, by day
//	GET /api/live/{id}  the live TV channels to watch an event on, checked on demand
//	GET /api/brief      one person's briefing (brief.go); /api/profiles keeps named ones
//
//	GET /robots.txt     crawlers welcome, or none (NoRobots)
//
// When a token is set, every request needs it: as a bearer header, or as the
// cookie GET /?token=... sets once (then the page redirects to a clean URL).
// In public mode (Public) no request does: see public.go.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/live"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/news"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

//go:embed static
var static embed.FS

// Step is the width of one bar of the activity strip.
const Step = 15 * time.Minute

// Window is how far back the page looks.
const Window = 24 * time.Hour

// Pulse is the world's activity since a time.
type Pulse = store.Pulse

// Activity measures the pulse since then, in steps of step; *store.Store
// does.
type Activity interface {
	Activity(ctx context.Context, since time.Time, step time.Duration, steps int) (Pulse, error)
}

// Options are what the page reads from.
type Options struct {
	Store    model.Store
	Activity Activity      // nil: the strip stays empty
	Stories  Stories       // nil: read from Store when it keeps storylines
	Live     *live.Checker // nil: a checker of YouTube itself
	Token    string        // "" serves everyone
	Now      func() time.Time
	// Public serves the page and GET /api/* without the token, rate-limited
	// and cacheable (public.go); handlers must then leave out what is not
	// headlines and links, such as articles' summaries.
	Public     bool
	TrustProxy bool           // take the client's address from CF-Connecting-IP / X-Forwarded-For
	NoRobots   bool           // /robots.txt disallows every crawler
	Embedder   model.Embedder // matches /api/brief's interests by meaning; nil: by topic and words
}

// Handler serves the page on / and its JSON under /api/.
func Handler(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Stories == nil {
		o.Stories, _ = o.Store.(Stories)
	}
	if o.Live == nil {
		o.Live = live.NewChecker(live.Options{})
	}
	files, _ := fs.Sub(static, "static")
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/events", o.events)
	mux.HandleFunc("GET /api/event/{id}", o.event)
	mux.HandleFunc("GET /api/activity", o.activity)
	mux.HandleFunc("GET /api/stories", o.stories)
	mux.HandleFunc("GET /api/story/{id}", o.story)
	mux.HandleFunc("GET /api/live/{id}", o.liveFor)
	o.briefRoutes(mux)
	guard := o.auth
	if o.Public {
		guard = o.public
	}
	top := http.NewServeMux()
	top.HandleFunc("GET /robots.txt", robots(o.NoRobots))
	top.Handle("/", guard(mux))
	return secure(top)
}

// CSP is the page's Content-Security-Policy: its own scripts, styles and
// JSON only, no inline code, and YouTube's embeds as the only frames. Every
// headline comes from the outside world: should one ever reach the page as
// HTML, the browser still runs nothing.
const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; frame-src https://www.youtube.com https://www.youtube-nocookie.com; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

// secure sets the security headers on every response.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", CSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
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
	if e.Articles == 0 && !e.LastSeen.After(time.Unix(0, 0)) {
		// merged into another event by the clusterer, emptied
		http.Error(w, "no such event: merged into another", http.StatusNotFound)
		return
	}
	send(w, map[string]any{"event": eventOf(e), "groups": groups(arts)})
}

// groups sorts the articles by outlet country, the most covering country
// first and unknown last; within a country one headline per outlet comes
// before the second of any, the newest first.
func groups(arts []model.Article) []group {
	var out []group
	for _, grp := range news.ByCountry(arts) {
		list := slices.Clone(grp.Articles)
		slices.SortStableFunc(list, func(a, b model.Article) int { return b.Published.Compare(a.Published) })
		list = news.OutletsFirst(list)
		g := group{Country: grp.Country, Outlets: grp.Outlets, Headlines: make([]headline, 0, min(len(list), maxPerCountry))}
		for _, a := range list[:min(len(list), maxPerCountry)] {
			g.Headlines = append(g.Headlines, headline{Title: a.Title, URL: a.URL, Outlet: a.Source, Lang: a.Lang, Published: a.Published})
		}
		out = append(out, g)
	}
	if out == nil {
		out = []group{}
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
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if _, public := w.(*cacheOK); !public { // public mode sets its own
		w.Header().Set("Cache-Control", "no-store")
	}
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
