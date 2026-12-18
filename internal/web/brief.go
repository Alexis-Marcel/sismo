package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/brief"
	"github.com/Alexis-Marcel/sismo/internal/news"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// briefItem is an event of a briefing: the shape of /api/events' items, and
// why it is there.
type briefItem struct {
	eventJSON
	Why          string `json:"why"`
	LocalSources int    `json:"local_sources"`
}

type briefSection struct {
	Key      string      `json:"key"`
	Kind     string      `json:"kind"`
	Title    string      `json:"title"`
	Code     string      `json:"code,omitempty"`
	Interest string      `json:"interest,omitempty"`
	Events   []briefItem `json:"events"`
}

// brief serves GET /api/brief?profile=&country=FR&neighbors=1&interests=tech,mécanique&since=24h&per=5:
// one person's briefing, explicit params over the profile's. Headlines and
// counts only: no article summary, public mode or not.
func (o Options) brief(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := brief.Params{Profile: strings.TrimSpace(q.Get("profile")), Country: strings.ToUpper(strings.TrimSpace(q.Get("country")))}
	if p.Profile != "" && o.Public && !o.hasToken(r) {
		http.Error(w, "forbidden: profiles need the token", http.StatusForbidden)
		return
	}
	p.Neighbors = q.Get("neighbors") == "1" || q.Get("neighbors") == "true"
	for _, in := range strings.Split(q.Get("interests"), ",") {
		if in = strings.TrimSpace(in); in != "" && len(p.Interests) < 10 {
			p.Interests = append(p.Interests, in)
		}
	}
	if s := q.Get("since"); s != "" {
		d, err := news.ParseDuration(s)
		if err != nil || d > 7*24*time.Hour {
			http.Error(w, "bad since: up to 7d", http.StatusBadRequest)
			return
		}
		p.Since = d
	}
	if s := q.Get("per"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			http.Error(w, "bad per", http.StatusBadRequest)
			return
		}
		p.Per = min(n, 20)
	}
	b, err := brief.Build(r.Context(), o.Store, o.Embedder, p)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "no such profile", http.StatusNotFound)
			return
		}
		fail(w, err)
		return
	}
	secs := make([]briefSection, 0, len(b.Sections))
	for _, s := range b.Sections {
		bs := briefSection{Key: s.Key, Kind: s.Kind, Title: s.Title, Code: s.Code, Interest: s.Interest, Events: make([]briefItem, 0, len(s.Events))}
		for _, it := range s.Events {
			bs.Events = append(bs.Events, briefItem{eventJSON: eventOf(it.Event), Why: it.Why, LocalSources: it.LocalSources})
		}
		secs = append(secs, bs)
	}
	send(w, map[string]any{"profile": b.Profile, "country": b.Country, "neighbors": b.Neighbors, "sections": secs})
}

// profileJSON is a saved profile as the page reads and writes it.
type profileJSON struct {
	Name      string    `json:"name"`
	Country   string    `json:"country"`
	Neighbors bool      `json:"neighbors"`
	Interests []string  `json:"interests"`
	Since     string    `json:"since,omitempty"`
	Per       int       `json:"per,omitempty"`
	Updated   time.Time `json:"updated"`
}

func profileOf(p store.Profile) profileJSON {
	o := profileJSON{Name: p.Name, Country: p.Country, Neighbors: p.Neighbors, Interests: p.Interests, Per: p.Per, Updated: p.Updated}
	if o.Interests == nil {
		o.Interests = []string{}
	}
	if p.Since > 0 {
		o.Since = p.Since.String()
	}
	return o
}

// profiler is a store that keeps profiles.
type profiler interface {
	Profiles(ctx context.Context) ([]store.Profile, error)
	SaveProfile(ctx context.Context, p store.Profile) error
	DeleteProfile(ctx context.Context, name string) error
}

func (o Options) profiler(w http.ResponseWriter) (profiler, bool) {
	ps, ok := o.Store.(profiler)
	if !ok {
		http.Error(w, "this store keeps no profiles", http.StatusNotImplemented)
	}
	return ps, ok
}

// profiles serves GET /api/profiles.
func (o Options) profiles(w http.ResponseWriter, r *http.Request) {
	ps, ok := o.profiler(w)
	if !ok {
		return
	}
	all, err := ps.Profiles(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]profileJSON, len(all))
	for i, p := range all {
		out[i] = profileOf(p)
	}
	send(w, map[string]any{"profiles": out})
}

// maxProfileBody caps a profile's JSON.
const maxProfileBody = 16 << 10

// putProfile serves PUT /api/profiles/{name}: the whole profile, replaced.
func (o Options) putProfile(w http.ResponseWriter, r *http.Request) {
	ps, ok := o.profiler(w)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	var in profileJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProfileBody)).Decode(&in); err != nil || name == "" || len(name) > 64 {
		http.Error(w, "bad profile", http.StatusBadRequest)
		return
	}
	p := store.Profile{Name: name, Country: strings.ToUpper(strings.TrimSpace(in.Country)), Neighbors: in.Neighbors, Per: min(max(in.Per, 0), 20)}
	for _, x := range in.Interests {
		if x = strings.TrimSpace(x); x != "" && len(p.Interests) < 20 {
			p.Interests = append(p.Interests, x)
		}
	}
	if in.Since != "" {
		d, err := news.ParseDuration(in.Since)
		if err != nil {
			http.Error(w, "bad since", http.StatusBadRequest)
			return
		}
		p.Since = d
	}
	if err := ps.SaveProfile(r.Context(), p); err != nil {
		fail(w, err)
		return
	}
	p.Updated = o.Now()
	send(w, profileOf(p))
}

// deleteProfile serves DELETE /api/profiles/{name}.
func (o Options) deleteProfile(w http.ResponseWriter, r *http.Request) {
	ps, ok := o.profiler(w)
	if !ok {
		return
	}
	if err := ps.DeleteProfile(r.Context(), r.PathValue("name")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "no such profile", http.StatusNotFound)
			return
		}
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (o Options) briefRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/brief", o.brief)
	mux.HandleFunc("GET /api/profiles", o.profiles)
	mux.HandleFunc("PUT /api/profiles/{name}", o.putProfile)
	mux.HandleFunc("DELETE /api/profiles/{name}", o.deleteProfile)
}
