package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/engine"
	"github.com/Alexis-Marcel/sismo/internal/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// brief is the compact shape of an event in world_events and the resources.
type brief struct {
	ID           int64    `json:"id"`
	Title        string   `json:"title"`
	Topic        string   `json:"topic"`
	Score        float64  `json:"score"`
	Articles     int      `json:"articles"`
	Sources      int      `json:"sources"`
	Countries    int      `json:"countries"`
	TopCountries []string `json:"top_countries"`
	Rising       bool     `json:"rising"`
	Headline     *struct {
		Title, Outlet, URL string
	} `json:"headline"`
}

func TestEndToEnd(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	db := filepath.Join(t.TempDir(), "sismo.db")
	s := start(t, w, db)
	defer s.st.Close()

	updated := make(chan string, 4)
	cs := s.client(t, &mcp.ClientOptions{ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) {
		updated <- r.Params.URI
	}})
	if err := cs.Subscribe(ctx, &mcp.SubscribeParams{URI: "world://rising"}); err != nil {
		t.Fatal(err)
	}

	// Phase 1: a calm morning.
	s.eng.Once(ctx)
	articles := count(t, db, "SELECT count(*) FROM articles")
	events := count(t, db, "SELECT count(*) FROM events")
	if articles < 60 || events == 0 {
		t.Fatalf("after one fetch: %d articles, %d events", articles, events)
	}
	if n := count(t, db, "SELECT count(*) FROM articles WHERE event_id IS NULL OR event_id = 0"); n != 0 {
		t.Errorf("%d articles left without an event", n)
	}

	// world_status: every source read once without error, totals that add up.
	var status struct {
		Sources []struct {
			Name      string `json:"name"`
			Fetches   int    `json:"fetches"`
			New       int    `json:"new"`
			LastError string `json:"last_error"`
		} `json:"sources"`
		New   int `json:"new"`
		Today int `json:"events_24h"`
	}
	call(t, cs, "world_status", nil, &status)
	var names []string
	sum := 0
	for _, src := range status.Sources {
		names = append(names, src.Name)
		sum += src.New
		if src.Fetches != 1 || src.LastError != "" || src.New == 0 {
			t.Errorf("source %s: %+v", src.Name, src)
		}
	}
	if !slices.Equal(names, []string{"arxiv", "gdelt", "hn", "rss"}) {
		t.Errorf("sources %v", names)
	}
	if status.New != articles || sum != articles {
		t.Errorf("status new %d (sum %d), store has %d articles", status.New, sum, articles)
	}
	if status.Today != events {
		t.Errorf("events_24h %d, store has %d events", status.Today, events)
	}

	// world_events: the compact shape, highest score first.
	var list struct {
		Since  string            `json:"since"`
		Events []json.RawMessage `json:"events"`
	}
	call(t, cs, "world_events", map[string]any{"limit": 10}, &list)
	if len(list.Events) != 10 {
		t.Fatalf("world_events: %d events, want 10", len(list.Events))
	}
	var briefs []brief
	for _, raw := range list.Events {
		var keys map[string]any
		json.Unmarshal(raw, &keys)
		for _, k := range []string{"centroid", "langs", "places", "velocity", "headlines"} {
			if _, ok := keys[k]; ok {
				t.Errorf("compact event has %q: %s", k, raw)
			}
		}
		var b brief
		json.Unmarshal(raw, &b)
		if b.ID == 0 || b.Title == "" || b.Topic == "" || b.Articles == 0 || b.Sources == 0 || b.Headline == nil || b.Headline.URL == "" {
			t.Errorf("incomplete event: %s", raw)
		}
		if len(b.TopCountries) > 5 {
			t.Errorf("top_countries %v", b.TopCountries)
		}
		briefs = append(briefs, b)
	}
	if !slices.IsSortedFunc(briefs, func(a, b brief) int { return compareFloat(b.Score, a.Score) }) {
		t.Errorf("not by score: %+v", briefs)
	}
	top := briefs[0]
	// The port strike: two outlets, two countries, same headline.
	if !strings.Contains(top.Title, "Port strike") || top.Sources != 2 || top.Countries != 2 {
		t.Errorf("top story: %+v", top)
	}

	// world_event and world_compare on the top one.
	var ev struct {
		Event struct {
			ID    int64    `json:"id"`
			Langs []string `json:"langs"`
		} `json:"event"`
		ByCountry []struct {
			Country  string            `json:"country"`
			Articles int               `json:"articles"`
			Items    []json.RawMessage `json:"items"`
		} `json:"by_country"`
		Total int `json:"total"`
	}
	call(t, cs, "world_event", map[string]any{"id": top.ID}, &ev)
	if ev.Event.ID != top.ID || ev.Total != top.Articles || len(ev.ByCountry) != 2 {
		t.Errorf("world_event: %+v", ev)
	}
	var cmp struct {
		ByCountry []struct {
			Country string `json:"country"`
			Items   []struct {
				Title, Outlet, Summary string
			} `json:"items"`
		} `json:"by_country"`
	}
	call(t, cs, "world_compare", map[string]any{"id": top.ID}, &cmp)
	var countries []string
	for _, g := range cmp.ByCountry {
		countries = append(countries, g.Country)
	}
	slices.Sort(countries)
	if !slices.Equal(countries, []string{"FR", "US"}) {
		t.Errorf("world_compare countries %v: %+v", countries, cmp)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "world_event", Arguments: map[string]any{"id": 999999}})
	if err != nil || !res.IsError {
		t.Errorf("world_event on a missing id: %v, %+v", err, res)
	}

	// world_search: whole words only, "strike" is not "Strikers".
	var found struct {
		Articles []struct {
			Title   string `json:"title"`
			EventID int64  `json:"event_id"`
		} `json:"articles"`
		Events []brief `json:"events"`
	}
	call(t, cs, "world_search", map[string]any{"query": "strike"}, &found)
	if len(found.Articles) != 2 || len(found.Events) != 1 || found.Events[0].ID != top.ID {
		t.Errorf("search strike: %+v", found)
	}
	for _, a := range found.Articles {
		if strings.Contains(a.Title, "Strikers") || a.EventID != top.ID {
			t.Errorf("search strike found %+v", a)
		}
	}

	// Resources: today has the stories, rising has none yet.
	var today struct {
		Events []brief `json:"events"`
	}
	read(t, cs, "world://today", &today)
	if len(today.Events) == 0 || today.Events[0].ID != top.ID {
		t.Errorf("world://today: %+v", today.Events)
	}
	var rising struct {
		JustRose []int64 `json:"just_rose"`
		Events   []brief `json:"events"`
	}
	read(t, cs, "world://rising", &rising)
	if len(rising.Events) != 0 {
		t.Errorf("rising before the quake: %+v", rising.Events)
	}

	// Phase 2: eight outlets publish the quake within the hour.
	w.setPhase(2)
	s.eng.Once(ctx)
	select {
	case uri := <-updated:
		if uri != "world://rising" {
			t.Errorf("notified of %s", uri)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification on world://rising")
	}
	read(t, cs, "world://rising", &rising)
	if len(rising.Events) != 1 || len(rising.JustRose) != 1 || rising.Events[0].ID != rising.JustRose[0] {
		t.Fatalf("world://rising after the quake: %+v", rising)
	}
	quake := rising.Events[0]
	if !strings.HasPrefix(quake.Title, quakeTitle) || quake.Sources != len(quakeOutlets) || quake.Countries != len(quakeOutlets) || !quake.Rising {
		t.Errorf("quake: %+v", quake)
	}
	var risingList struct {
		Events []brief `json:"events"`
	}
	call(t, cs, "world_events", map[string]any{"rising": true}, &risingList)
	if len(risingList.Events) != 1 || risingList.Events[0].ID != quake.ID {
		t.Errorf("world_events rising: %+v", risingList.Events)
	}
	call(t, cs, "world_events", map[string]any{"limit": 1}, &risingList)
	if risingList.Events[0].ID != quake.ID {
		t.Errorf("the quake is not the top story: %+v", risingList.Events)
	}
	// A second fetch with nothing new does not notify again.
	s.eng.Once(ctx)
	select {
	case uri := <-updated:
		t.Errorf("notified again of %s with nothing new", uri)
	case <-time.After(200 * time.Millisecond):
	}

	// The web page's JSON, on the same store.
	h := web.Handler(web.Options{Store: s.st, Activity: s.st, Token: "secret"})
	var page struct {
		Events []struct {
			ID     int64 `json:"id"`
			Rising bool  `json:"rising"`
		} `json:"events"`
	}
	get(t, h, "/api/events", "secret", &page)
	if len(page.Events) != count(t, db, "SELECT count(*) FROM events") || page.Events[0].ID != quake.ID || !page.Events[0].Rising {
		t.Errorf("/api/events: %d events, first %+v", len(page.Events), page.Events[:min(1, len(page.Events))])
	}
	var pulse struct {
		Counts []int `json:"counts"`
		Events int   `json:"events"`
		Rising int   `json:"rising"`
	}
	get(t, h, "/api/activity", "secret", &pulse)
	total := 0
	for _, c := range pulse.Counts {
		total += c
	}
	if len(pulse.Counts) != 96 || total == 0 || pulse.Rising != 1 {
		t.Errorf("/api/activity: %d steps, %d articles, %+v", len(pulse.Counts), total, pulse)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/events", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("/api/events without the token: %d", rec.Code)
	}
}

// TestColdStartQuiet: on an empty store, the first hours report nothing
// rising, since every story is new to sismo.
func TestColdStartQuiet(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	s := start(t, w, filepath.Join(t.TempDir(), "sismo.db"), func(o *engine.Options) { o.ColdQuiet = 0 })
	defer s.st.Close()
	updated := make(chan string, 4)
	cs := s.client(t, &mcp.ClientOptions{ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) {
		updated <- r.Params.URI
	}})
	if err := cs.Subscribe(ctx, &mcp.SubscribeParams{URI: "world://rising"}); err != nil {
		t.Fatal(err)
	}
	s.eng.Once(ctx)
	w.setPhase(2)
	s.eng.Once(ctx)
	select {
	case uri := <-updated:
		t.Errorf("notified of %s during a cold start", uri)
	case <-time.After(200 * time.Millisecond):
	}
	var rising struct {
		Events []brief `json:"events"`
	}
	read(t, cs, "world://rising", &rising)
	if len(rising.Events) != 0 {
		t.Errorf("rising during a cold start: %+v", rising.Events)
	}
}

func get(t *testing.T, h http.Handler, path, token string, out any) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func compareFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
