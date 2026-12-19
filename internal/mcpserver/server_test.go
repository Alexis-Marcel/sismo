package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/engine"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/Alexis-Marcel/sismo/internal/wake"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var now = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

// fakeStore holds events and articles in memory.
type fakeStore struct {
	model.Store
	events   []model.Event
	articles []model.Article
	queries  []model.EventQuery
}

func (s *fakeStore) Events(_ context.Context, q model.EventQuery) ([]model.Event, error) {
	s.queries = append(s.queries, q)
	var out []model.Event
	for _, e := range s.events {
		if e.LastSeen.Before(q.Since) || (q.Topic != "" && e.Topic != q.Topic) || (q.Rising && !e.Rising) ||
			(q.Country != "" && !slices.Contains(e.Countries, q.Country)) || (q.Place != "" && !slices.Contains(e.Places, q.Place)) {
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b model.Event) int { return int(b.Score - a.Score) })
	return out[:min(len(out), cmpOr(q.Limit, 20))], nil
}

func cmpOr(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

func (s *fakeStore) Event(_ context.Context, id int64) (model.Event, []model.Article, error) {
	i := slices.IndexFunc(s.events, func(e model.Event) bool { return e.ID == id })
	if i < 0 {
		return model.Event{}, nil, fmt.Errorf("event %d: %w", id, store.ErrNotFound)
	}
	var arts []model.Article
	for _, a := range s.articles {
		if a.EventID == id {
			arts = append(arts, a)
		}
	}
	return s.events[i], arts, nil
}

func (s *fakeStore) Search(_ context.Context, words string, since time.Time, limit int) ([]model.Article, error) {
	var out []model.Article
	for _, a := range s.articles {
		if strings.Contains(strings.ToLower(a.Title+" "+a.Summary), strings.ToLower(words)) && !a.Published.Before(since) {
			out = append(out, a)
		}
	}
	return out[:min(len(out), limit)], nil
}

// world is a small world: a summit covered by 3 countries (FR has 10
// articles from 2 outlets), a rising quake, an old story.
func world() *fakeStore {
	s := &fakeStore{events: []model.Event{
		{ID: 1, Title: "Summit in Geneva", Topic: "geopolitics", Score: 9, Articles: 13, Sources: 4, Countries: []string{"DE", "FR", "US"},
			Langs: []string{"de", "en", "fr"}, Places: []string{"CH"}, FirstSeen: now.Add(-5 * time.Hour), LastSeen: now.Add(-time.Hour), Centroid: []float32{0.1, 0.2}},
		{ID: 2, Title: "Quake hits the coast", Topic: "climate", Score: 5, Articles: 2, Sources: 2, Countries: []string{"JP"},
			Langs: []string{"ja"}, Places: []string{"JP"}, FirstSeen: now.Add(-time.Hour), LastSeen: now, Rising: true, Velocity: 2},
		{ID: 3, Title: "Old news", Topic: "economy", Score: 20, FirstSeen: now.Add(-72 * time.Hour), LastSeen: now.Add(-48 * time.Hour)},
	}}
	add := func(ev int64, src, country, lang, title string, h int) {
		s.articles = append(s.articles, model.Article{ID: int64(len(s.articles) + 1), EventID: ev, Source: src, Country: country, Lang: lang,
			Title: title, Summary: "About " + title + ". " + strings.Repeat("More words here. ", 40),
			URL: fmt.Sprintf("https://%s/%d", src, len(s.articles)), Published: now.Add(-time.Duration(h) * time.Hour)})
	}
	for i := range 10 {
		src := "lemonde.example.org"
		if i%2 == 1 {
			src = "lefigaro.example.org"
		}
		add(1, src, "FR", "fr", fmt.Sprintf("Sommet à Genève %d", i), 2)
	}
	add(1, "spiegel.example.org", "DE", "de", "Gipfel in Genf", 3)
	add(1, "nyt.example.org", "US", "en", "Summit in Geneva", 4)
	add(1, "blog.example.org", "", "en", "Geneva summit thoughts", 4)
	add(2, "nhk.example.org", "JP", "ja", "地震", 1)
	add(2, "asahi.example.org", "JP", "ja", "地震 速報", 0)
	return s
}

type client struct {
	t     *testing.T
	cs    *mcp.ClientSession
	mu    sync.Mutex
	heard []string
}

func connect(t *testing.T, st model.Store, status func() engine.Status) (*Server, *client) {
	t.Helper()
	srv := New(Options{Store: st, Status: status, Version: "test", Now: func() time.Time { return now }})
	ctx := context.Background()
	stt, ct := mcp.NewInMemoryTransports()
	ss, err := srv.MCP().Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	c := &client{t: t}
	c.cs, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) {
			c.mu.Lock()
			c.heard = append(c.heard, r.Params.URI)
			c.mu.Unlock()
		},
	}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.cs.Close() })
	return srv, c
}

// call calls a tool and decodes its structured output; it returns the error
// text when the tool failed.
func (c *client) call(name string, args map[string]any, out any) string {
	c.t.Helper()
	res, err := c.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		c.t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		return res.Content[0].(*mcp.TextContent).Text
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if strings.Contains(string(raw), "centroid") {
		c.t.Fatalf("%s shows centroids: %s", name, raw)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		c.t.Fatalf("%s: %v in %s", name, err, raw)
	}
	return ""
}

// raw calls a tool and returns its JSON text.
func (c *client) raw(name string, args map[string]any) string {
	c.t.Helper()
	res, err := c.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		c.t.Fatalf("%s: %v %+v", name, err, res)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

func TestTools(t *testing.T) {
	_, c := connect(t, world(), nil)
	res, err := c.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
		if len(tl.Description) < 80 || (!tl.Annotations.ReadOnlyHint && tl.Name != "world_watch" && tl.Name != "world_profile") {
			t.Errorf("tool %s: description and read-only hint wanted", tl.Name)
		}
	}
	// No output schemas: they doubled tools/list for a model that reads the
	// description.
	if raw, _ := json.Marshal(res); len(raw) > 11500 {
		t.Errorf("tools/list is %d bytes", len(raw))
	}
	slices.Sort(names)
	if want := []string{"world_brief", "world_compare", "world_event", "world_events", "world_live", "world_profile", "world_search", "world_status", "world_stories", "world_story", "world_watch"}; !slices.Equal(names, want) {
		t.Fatalf("tools %v", names)
	}
	if ins := c.cs.InitializeResult().Instructions; !strings.Contains(ins, "world_events") {
		t.Fatalf("instructions %q", ins)
	}
}

type briefsOut struct {
	Since  string       `json:"since"`
	Events []eventBrief `json:"events"`
}

type detailsOut struct {
	Events []eventOut `json:"events"`
}

func TestWorldEvents(t *testing.T) {
	st := world()
	_, c := connect(t, st, nil)
	var out briefsOut
	if e := c.call("world_events", nil, &out); e != "" {
		t.Fatal(e)
	}
	if len(out.Events) != 2 || out.Events[0].ID != 1 || out.Events[1].ID != 2 || out.Since != "2026-03-09T12:00:00Z" {
		t.Fatalf("events %+v", out)
	}
	// Short shape: counts, the most covering countries, one headline.
	b := out.Events[0]
	if b.Countries != 3 || !slices.Equal(b.TopCountries, []string{"FR", "DE", "US"}) || b.Headline == nil ||
		b.Headline.URL == "" || b.Headline.Published == "" {
		t.Fatalf("brief %+v", b)
	}
	raw := c.raw("world_events", nil)
	for _, field := range []string{`"langs"`, `"headlines"`, `"velocity"`, `"summary"`} {
		if strings.Contains(raw, field) {
			t.Errorf("short shape shows %s: %s", field, raw)
		}
	}

	var full detailsOut
	if e := c.call("world_events", map[string]any{"detail": true}, &full); e != "" {
		t.Fatal(e)
	}
	// Three headlines from three countries, the newest of each first.
	var countries []string
	for _, h := range full.Events[0].Headlines {
		countries = append(countries, h.Country)
	}
	if !slices.Equal(countries, []string{"FR", "DE", "US"}) || full.Events[0].Headlines[0].URL == "" || full.Events[0].Headlines[0].Summary != "" ||
		!slices.Equal(full.Events[0].Langs, []string{"de", "en", "fr"}) {
		t.Fatalf("detail %+v", full.Events[0])
	}

	if e := c.call("world_events", map[string]any{"since": "3d", "topic": "Economy", "country": "fr", "rising": false, "limit": 500}, &out); e != "" {
		t.Fatal(e)
	}
	q := st.queries[len(st.queries)-1]
	if q.Topic != "economy" || q.Country != "FR" || q.Limit != 50 || !q.Since.Equal(now.Add(-72*time.Hour)) {
		t.Fatalf("query %+v", q)
	}
	if e := c.call("world_events", map[string]any{"rising": true, "since": "2026-03-10T06:00:00Z"}, &out); e != "" || len(out.Events) != 1 || !out.Events[0].Rising {
		t.Fatalf("rising: %s %+v", e, out)
	}
	if e := c.call("world_events", map[string]any{"topic": "gossip"}, &out); !strings.Contains(e, "geopolitics") {
		t.Fatalf("bad topic: %q", e)
	}
	if e := c.call("world_events", map[string]any{"since": "yesterday"}, &out); !strings.Contains(e, "6h") {
		t.Fatalf("bad since: %q", e)
	}
}

func TestWorldEvent(t *testing.T) {
	_, c := connect(t, world(), nil)
	var out eventDetailOut
	if e := c.call("world_event", map[string]any{"id": 1}, &out); e != "" {
		t.Fatal(e)
	}
	if out.Total != 13 || out.Shown != 11 || len(out.Countries) != 4 {
		t.Fatalf("event %+v", out)
	}
	fr := out.Countries[0]
	if fr.Country != "FR" || fr.Articles != 10 || fr.Outlets != 2 || len(fr.Items) != 8 {
		t.Fatalf("FR %+v", fr)
	}
	// One per outlet first.
	if fr.Items[0].Outlet == fr.Items[1].Outlet {
		t.Fatalf("FR items %+v", fr.Items[:2])
	}
	if out.Countries[1].Country != "DE" || out.Countries[3].Country != "??" {
		t.Fatalf("groups %+v", out.Countries)
	}
	if e := c.call("world_event", map[string]any{"id": 42}, &out); !strings.Contains(e, "no event 42 (it may have been pruned)") {
		t.Fatalf("missing event: %q", e)
	}
	w := world()
	w.events = append(w.events, model.Event{ID: 43, Title: "Summit, merged", FirstSeen: time.Unix(0, 0), LastSeen: time.Unix(0, 0)})
	_, c = connect(t, w, nil)
	if e := c.call("world_event", map[string]any{"id": 43}, &out); !strings.Contains(e, "merged into another") {
		t.Fatalf("merged event: %q", e)
	}
}

func TestWorldCompare(t *testing.T) {
	_, c := connect(t, world(), nil)
	var out compareOut
	if e := c.call("world_compare", map[string]any{"id": 1}, &out); e != "" {
		t.Fatal(e)
	}
	if len(out.Countries) != 4 || len(out.Countries[0].Items) != 6 {
		t.Fatalf("compare %+v", out)
	}
	it := out.Countries[1].Items[0]
	if it.Title != "Gipfel in Genf" || it.Lang != "de" || !strings.HasPrefix(it.Summary, "About Gipfel") || len([]rune(it.Summary)) > 401 {
		t.Fatalf("item %+v", it)
	}
}

func TestWorldSearch(t *testing.T) {
	_, c := connect(t, world(), nil)
	var out searchOut
	if e := c.call("world_search", map[string]any{"query": "genf"}, &out); e != "" {
		t.Fatal(e)
	}
	if len(out.Articles) != 1 || out.Articles[0].EventID != 1 || len(out.Articles[0].Summary) < 500 || len(out.Events) != 1 || out.Events[0].ID != 1 {
		t.Fatalf("search %+v", out)
	}
	if e := c.call("world_search", map[string]any{"query": " "}, &out); !strings.Contains(e, "empty") {
		t.Fatalf("empty query: %q", e)
	}
}

func TestWorldStatus(t *testing.T) {
	status := func() engine.Status {
		return engine.Status{Sources: []engine.SourceStatus{{Name: "rss", Every: "10m0s", LastFetch: now, LastError: "timeout", Fetched: 40, New: 30}}, Fetched: 40, New: 30}
	}
	_, c := connect(t, world(), status)
	var out statusOut
	if e := c.call("world_status", nil, &out); e != "" {
		t.Fatal(e)
	}
	if len(out.Sources) != 1 || out.Sources[0].LastError != "timeout" || out.New != 30 || out.Today != 2 || out.Now == "" {
		t.Fatalf("status %+v", out)
	}
}

// A client subscribed to world://rising hears each rise and reads the rising
// stories.
func TestRisingSubscription(t *testing.T) {
	srv, c := connect(t, world(), nil)
	ctx := context.Background()
	if caps := c.cs.InitializeResult().Capabilities; caps.Resources == nil || !caps.Resources.Subscribe {
		t.Fatalf("no subscriptions offered: %+v", caps.Resources)
	}
	if err := c.cs.Subscribe(ctx, &mcp.SubscribeParams{URI: risingURI}); err != nil {
		t.Fatal(err)
	}
	srv.Risen(nil) // nothing rose: nothing said
	// The subscription may be registered just after Subscribe returns (with
	// the newest protocol, a listen stream): rise until it is heard.
	deadline := time.Now().Add(5 * time.Second)
	for {
		srv.Risen([]model.Event{{ID: 2}})
		c.mu.Lock()
		heard := slices.Clone(c.heard)
		c.mu.Unlock()
		if len(heard) > 0 {
			if slices.ContainsFunc(heard, func(u string) bool { return u != risingURI }) {
				t.Fatalf("heard %v", heard)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no notification")
		}
		time.Sleep(20 * time.Millisecond)
	}
	res, err := c.cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: risingURI})
	if err != nil {
		t.Fatal(err)
	}
	var doc risingDoc
	if err := json.Unmarshal([]byte(res.Contents[0].Text), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 1 || doc.Events[0].ID != 2 || !slices.Equal(doc.JustRose, []int64{2}) || doc.LastRisen == "" || doc.Events[0].Headline == nil {
		t.Fatalf("rising %+v", doc)
	}

	res, err = c.cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: todayURI})
	if err != nil {
		t.Fatal(err)
	}
	var today briefsOut
	if err := json.Unmarshal([]byte(res.Contents[0].Text), &today); err != nil || len(today.Events) != 2 {
		t.Fatalf("today %v %+v", err, today)
	}
}

func TestParseSince(t *testing.T) {
	for in, want := range map[string]time.Time{
		"":                     now.Add(-24 * time.Hour),
		"6h":                   now.Add(-6 * time.Hour),
		"1.5d":                 now.Add(-36 * time.Hour),
		"2026-03-01":           time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		"2026-03-10T08:00:00Z": now.Add(-4 * time.Hour),
	} {
		got, err := parseSince(in, now, 24*time.Hour)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseSince(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"-3h", "soon", "0d"} {
		if _, err := parseSince(bad, now, time.Hour); err == nil {
			t.Errorf("parseSince(%q) accepted", bad)
		}
	}
}

func TestClip(t *testing.T) {
	if got := clip("short", 10); got != "short" {
		t.Fatal(got)
	}
	if got := clip("one two three four five", 12); got != "one two…" {
		t.Fatalf("%q", got)
	}
}

// On the real store an emptied event reads back with a zero LastSeen: it is
// still told merged.
func TestWorldEventMergedInStore(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/sismo.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	e := model.Event{Title: "Summit", FirstSeen: now, LastSeen: now, Articles: 2, Sources: 2}
	if err := st.SaveEvent(ctx, &e); err != nil {
		t.Fatal(err)
	}
	e.Articles, e.Sources, e.FirstSeen, e.LastSeen = 0, 0, time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC()
	if err := st.SaveEvent(ctx, &e); err != nil {
		t.Fatal(err)
	}
	_, c := connect(t, st, nil)
	var out eventOut
	if msg := c.call("world_event", map[string]any{"id": e.ID}, &out); !strings.Contains(msg, "merged into another") {
		t.Fatalf("merged event: %q", msg)
	}
}

// Without an embedding model, world_events and world_status say stories are
// not grouped; world_status shows the queue, the embedder, the heap and the
// last wake.
func TestStatusNoModel(t *testing.T) {
	status := func() engine.Status {
		return engine.Status{Sources: []engine.SourceStatus{}, Backlog: 12, Skipped: 3, DrainRate: 4.5, Embedder: "none", HeapBytes: 50 << 20}
	}
	woke := wake.Last{At: now, Reason: "queue 2000", Result: "ok"}
	srv := New(Options{Store: world(), Status: status, Version: "test", Now: func() time.Time { return now }, Wake: func() wake.Last { return woke }})
	ctx := context.Background()
	stt, ct := mcp.NewInMemoryTransports()
	ss, err := srv.MCP().Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	c := &client{t: t, cs: cs}
	var st statusOut
	if e := c.call("world_status", nil, &st); e != "" {
		t.Fatal(e)
	}
	if st.Backlog != 12 || st.Skipped != 3 || st.DrainRate != 4.5 || st.Embedder != "none" || st.HeapMB != 50 ||
		st.Wake == nil || st.Wake.Reason != "queue 2000" || !strings.Contains(st.Note, "not grouped") {
		t.Fatalf("status %+v", st)
	}
	var evs eventsOut
	if e := c.call("world_events", nil, &evs); e != "" || !strings.Contains(evs.Note, "no embedding model") {
		t.Fatalf("events %s %+v", e, evs)
	}
}
