package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

var now = time.Date(2026, 12, 18, 12, 7, 0, 0, time.UTC)

// fakeStore serves two events; only Events and Event are used.
type fakeStore struct {
	model.Store
	got model.EventQuery
}

func (f *fakeStore) Events(_ context.Context, q model.EventQuery) ([]model.Event, error) {
	f.got = q
	return []model.Event{
		{ID: 7, Title: "Bridge struck", Topic: "geopolitics", Score: 9.5, Rising: true, Places: []string{"UA"}, Countries: []string{"FR", "GB"}},
		{ID: 8, Title: "New model", Topic: "ai", Score: 3},
	}, nil
}

func (f *fakeStore) Event(_ context.Context, id int64) (model.Event, []model.Article, error) {
	if id != 7 {
		return model.Event{}, nil, store.ErrNotFound
	}
	t := now.Add(-time.Hour)
	return model.Event{ID: 7, Title: "Bridge struck"}, []model.Article{
		{Title: "a1", URL: "https://example.org/1", Source: "a.example.org", Country: "GB", Published: t},
		{Title: "a2", URL: "https://example.org/2", Source: "a.example.org", Country: "GB", Published: t.Add(time.Minute)},
		{Title: "b1", URL: "https://example.org/3", Source: "b.example.org", Country: "GB", Published: t},
		{Title: "c1", URL: "https://example.org/4", Source: "c.example.org", Country: "FR", Published: t},
		{Title: "x1", URL: "https://example.org/5", Source: "x.example.org", Published: t},
	}, nil
}

type fakeActivity struct{ since time.Time }

func (f *fakeActivity) Activity(_ context.Context, since time.Time, step time.Duration, steps int) (Pulse, error) {
	f.since = since
	out := make([]int, steps)
	out[steps-1] = 4
	return Pulse{Counts: out, Events: 9, Rising: 2, Countries: 5}, nil
}

func serve(t *testing.T, o Options) (*httptest.Server, *fakeStore) {
	t.Helper()
	st := &fakeStore{}
	o.Store = st
	o.Now = func() time.Time { return now }
	ts := httptest.NewServer(Handler(o))
	t.Cleanup(ts.Close)
	return ts, st
}

func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode == 200 && v != nil {
		if err := json.NewDecoder(res.Body).Decode(v); err != nil {
			t.Fatal(err)
		}
	}
	return res.StatusCode
}

func TestEvents(t *testing.T) {
	ts, st := serve(t, Options{})
	var out struct {
		Events []eventJSON `json:"events"`
		Topics []string    `json:"topics"`
	}
	if c := getJSON(t, ts.URL+"/api/events?topic=ai&limit=900", &out); c != 200 {
		t.Fatal(c)
	}
	if st.got.Topic != "ai" || st.got.Limit != 500 || !st.got.Since.Equal(now.Add(-Window)) {
		t.Fatalf("%+v", st.got)
	}
	if len(out.Events) != 2 || out.Events[0].ID != 7 || !out.Events[0].Rising || out.Events[1].Places == nil || len(out.Topics) == 0 {
		t.Fatalf("%+v", out)
	}
	if c := getJSON(t, ts.URL+"/api/events?topic=gossip", nil); c != 400 {
		t.Fatal("unknown topic:", c)
	}
}

func TestEvent(t *testing.T) {
	ts, _ := serve(t, Options{})
	var out struct {
		Event  eventJSON `json:"event"`
		Groups []group   `json:"groups"`
	}
	if c := getJSON(t, ts.URL+"/api/event/7", &out); c != 200 {
		t.Fatal(c)
	}
	// GB covers most, unknown last; one headline per outlet first, newest first
	var got []string
	for _, g := range out.Groups {
		var titles []string
		for _, h := range g.Headlines {
			titles = append(titles, h.Title)
		}
		got = append(got, g.Country+":"+strings.Join(titles, ","))
	}
	if strings.Join(got, " ") != "GB:a2,b1,a1 FR:c1 :x1" || out.Groups[0].Outlets != 2 {
		t.Fatal(got, out.Groups[0].Outlets)
	}
	if c := getJSON(t, ts.URL+"/api/event/99", nil); c != 404 {
		t.Fatal("missing event:", c)
	}
	if c := getJSON(t, ts.URL+"/api/event/x", nil); c != 400 {
		t.Fatal("bad id:", c)
	}
}

func TestActivity(t *testing.T) {
	act := &fakeActivity{}
	ts, _ := serve(t, Options{Activity: act})
	var out struct {
		Since  time.Time `json:"since"`
		Step   int       `json:"step_minutes"`
		Counts []int     `json:"counts"`
		Events int       `json:"events"`
		Rising int       `json:"rising"`
	}
	if c := getJSON(t, ts.URL+"/api/activity", &out); c != 200 {
		t.Fatal(c)
	}
	// 96 steps ending with the one in progress (12:00-12:15)
	want := time.Date(2026, 12, 17, 12, 15, 0, 0, time.UTC)
	if len(out.Counts) != 96 || out.Step != 15 || !out.Since.Equal(want) || !act.since.Equal(want) || out.Counts[95] != 4 || out.Events != 9 || out.Rising != 2 {
		t.Fatalf("%+v", out)
	}
}

func TestPage(t *testing.T) {
	ts, _ := serve(t, Options{})
	for _, p := range []string{"/", "/app.js", "/app.css", "/world.json"} {
		res, err := http.Get(ts.URL + p)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(p, res, err)
		}
		res.Body.Close()
	}
}

func TestAuth(t *testing.T) {
	ts, _ := serve(t, Options{Token: "s3cret"})
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, p := range []string{"/", "/api/events", "/?token=wrong"} {
		res, err := noFollow.Get(ts.URL + p)
		if err != nil || res.StatusCode != http.StatusUnauthorized {
			t.Fatal(p, res.StatusCode, err)
		}
	}
	res, err := noFollow.Get(ts.URL + "/?token=s3cret")
	if err != nil || res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatal(res.StatusCode, res.Header.Get("Location"), err)
	}
	c := res.Cookies()
	if len(c) != 1 || c[0].Name != cookieName || !c[0].HttpOnly || c[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("%+v", c)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.AddCookie(c[0])
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatal("cookie:", res.StatusCode, err)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatal("bearer:", res.StatusCode, err)
	}
}

// SQLActivity counts a real store's articles by step.
func TestSQLActivity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	since := now.Truncate(Step).Add(-time.Hour)
	var arts []model.Article
	for i, d := range []time.Duration{-time.Minute, 0, time.Minute, 16 * time.Minute, 50 * time.Minute, 2 * time.Hour} {
		arts = append(arts, model.Article{
			URL: "https://example.org/" + string(rune('a'+i)), Title: "t" + string(rune('a'+i)),
			Source: "example.org", Published: since.Add(d), Fetched: now,
		})
	}
	if _, err := st.AddArticles(context.Background(), arts); err != nil {
		t.Fatal(err)
	}
	act, err := OpenActivity(path)
	if err != nil {
		t.Fatal(err)
	}
	defer act.Close()
	ev := model.Event{Title: "e", LastSeen: now, Rising: true}
	if err := st.SaveEvent(context.Background(), &ev); err != nil {
		t.Fatal(err)
	}
	p, err := act.Activity(context.Background(), since, Step, 4)
	if err != nil {
		t.Fatal(err)
	}
	if p.Events != 1 || p.Rising != 1 {
		t.Fatalf("%+v", p)
	}
	got := p.Counts
	if len(got) != 4 || got[0] != 2 || got[1] != 1 || got[2] != 0 || got[3] != 1 {
		t.Fatal(got)
	}
}
