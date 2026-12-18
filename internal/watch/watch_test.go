package watch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

var (
	ctx = context.Background()
	now = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
)

func TestQuery(t *testing.T) {
	for _, c := range []struct {
		q, text string
		want    bool
	}{
		{"crypto", "Crypto markets fall", true},
		{"crypto", "Cryptocurrency markets fall", false}, // whole words
		{"MiCA, crypto regulation", "EU adopts MiCA rules", true},
		{"MiCA, crypto regulation", "New crypto regulation in Japan", true},
		{"MiCA, crypto regulation", "Crypto prices rise", false}, // a group needs all its words
		{"AI", "Vado ai mercati", false},                         // capitals only match capitals
		{"Genève", "Sommet à GENEVE", true},                      // case and accents folded
		{"AI act", "EU passes the AI Act", true},
		{"AI act", "Vado ai mercati: act now", false},
		{" , ,", "anything", false},
		{"crypto OR MiCA OR DAC8", "France applies DAC8", true},
		{"crypto OR MiCA OR DAC8", "Crypto rises", true},
		{"bitcoin or ether", "Bitcoin falls", false}, // a lowercase or is a word
		{"OR", "OR", false},
	} {
		q, _ := ParseQuery(c.q)
		if got := q.Match(c.text); got != c.want {
			t.Errorf("%q in %q: %v, want %v", c.q, c.text, got, c.want)
		}
	}
	if _, ok := ParseQuery(" , - "); ok {
		t.Error("an empty query parsed")
	}
}

// fakeEvents is a model.Store with events and articles.
type fakeEvents struct {
	model.Store
	mu     sync.Mutex
	events []model.Event
	arts   map[int64][]string // titles by event
	reads  int
}

// Search finds the events whose title holds the words, as articles.
func (f *fakeEvents) Search(_ context.Context, words string, since time.Time, _ int) ([]model.Article, error) {
	var out []model.Article
	for _, e := range f.events {
		if !e.LastSeen.Before(since) && strings.Contains(strings.ToLower(e.Title), strings.ToLower(words)) {
			out = append(out, model.Article{EventID: e.ID, Title: e.Title, Published: e.LastSeen})
		}
	}
	return out, nil
}

func (f *fakeEvents) Event(_ context.Context, id int64) (model.Event, []model.Article, error) {
	f.mu.Lock()
	f.reads++
	f.mu.Unlock()
	i := slices.IndexFunc(f.events, func(e model.Event) bool { return e.ID == id })
	if i < 0 {
		return model.Event{}, nil, errors.New("no event")
	}
	var arts []model.Article
	for _, t := range f.arts[id] {
		arts = append(arts, model.Article{EventID: id, Title: t})
	}
	return f.events[i], arts, nil
}

type heard struct {
	mu    sync.Mutex
	calls map[string][][]int64
}

func (h *heard) fn(name string, ids []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls[name] = append(h.calls[name], ids)
}

func newWatcher(t *testing.T, f *fakeEvents, st Store) (*Watcher, *heard) {
	t.Helper()
	w, err := New(ctx, f, st, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	h := &heard{calls: map[string][][]int64{}}
	w.OnMatch(h.fn)
	return w, h
}

func TestChanged(t *testing.T) {
	f := &fakeEvents{arts: map[int64][]string{
		2: {"Ledger annonce une faille", "Hardware wallet maker hacked"},
	}}
	w, h := newWatcher(t, f, NewMemory())
	if _, err := w.Add(ctx, Watch{Name: "Fundarr", Query: "MiCA, Ledger"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Add(ctx, Watch{Name: "japan", Query: "earthquake", Place: "jp", Topic: "climate", MinSources: 2}); err != nil {
		t.Fatal(err)
	}
	evs := []model.Event{
		{ID: 1, Title: "EU's MiCA enters into force", Sources: 5, LastSeen: now},
		{ID: 2, Title: "Wallet maker hit by breach", Sources: 3, LastSeen: now}, // by an article's title
		{ID: 3, Title: "MiCA: a small blog post", Sources: 2, LastSeen: now},    // too few outlets
		{ID: 4, Title: "Earthquake in Chile", Topic: "climate", Places: []string{"CL"}, Sources: 9, LastSeen: now},
		{ID: 5, Title: "Earthquake off Japan", Topic: "climate", Places: []string{"JP"}, Sources: 2, LastSeen: now},
	}
	f.events = evs
	if err := w.Changed(ctx, evs); err != nil {
		t.Fatal(err)
	}
	if got := h.calls["fundarr"]; len(got) != 1 || !slices.Equal(got[0], []int64{1, 2}) {
		t.Fatalf("fundarr heard %v", got)
	}
	if got := h.calls["japan"]; len(got) != 1 || !slices.Equal(got[0], []int64{5}) {
		t.Fatalf("japan heard %v", got)
	}
	// Changed again, the same stories are not told twice, and no article is
	// read again for a story every watch matched.
	reads := f.reads
	evs[2].Sources = 3 // now covered enough
	if err := w.Changed(ctx, evs); err != nil {
		t.Fatal(err)
	}
	if got := h.calls["fundarr"]; len(got) != 2 || !slices.Equal(got[1], []int64{3}) {
		t.Fatalf("fundarr heard %v", got)
	}
	if len(h.calls["japan"]) != 1 {
		t.Fatalf("japan heard %v", h.calls["japan"])
	}
	if f.reads-reads > 3 { // events 2, 3 and 4 for japan/fundarr titles at most
		t.Fatalf("%d article reads", f.reads-reads)
	}
	ms, _ := w.Matches(ctx, "fundarr")
	if len(ms) != 3 {
		t.Fatalf("matches %v", ms)
	}
	x, _ := w.Get("fundarr")
	if !x.Notified.Equal(now) || x.MinSources != DefaultMinSources {
		t.Fatalf("watch %+v", x)
	}
}

// A new watch records what it already matches without telling anyone.
func TestAddBackfills(t *testing.T) {
	f := &fakeEvents{events: []model.Event{
		{ID: 7, Title: "MiCA review", Sources: 4, LastSeen: now.Add(-time.Hour)},
		{ID: 8, Title: "MiCA history", Sources: 4, LastSeen: now.Add(-72 * time.Hour)},
	}}
	w, h := newWatcher(t, f, NewMemory())
	if _, err := w.Add(ctx, Watch{Name: "m", Query: "MiCA"}); err != nil {
		t.Fatal(err)
	}
	ms, _ := w.Matches(ctx, "m")
	if len(ms) != 1 || ms[0].EventID != 7 || len(h.calls) != 0 {
		t.Fatalf("matches %v heard %v", ms, h.calls)
	}
	if x, _ := w.Get("m"); !x.Notified.IsZero() {
		t.Fatalf("notified %v", x.Notified)
	}
	w.Changed(ctx, f.events[:1])
	if len(h.calls) != 0 {
		t.Fatalf("heard %v", h.calls)
	}
}

func TestAddChecks(t *testing.T) {
	w, _ := newWatcher(t, &fakeEvents{}, NewMemory())
	for _, x := range []Watch{
		{Name: "", Query: "a"},
		{Name: "bad name", Query: "a"},
		{Name: "ok", Query: " ,"},
		{Name: "ok", Query: "a", Topic: "gossip"},
	} {
		if _, err := w.Add(ctx, x); err == nil {
			t.Errorf("%+v accepted", x)
		}
	}
	if ok, err := w.Remove(ctx, "none"); ok || err != nil {
		t.Fatalf("remove none: %v %v", ok, err)
	}
	w.Add(ctx, Watch{Name: "a", Query: "x"})
	if ok, _ := w.Remove(ctx, "A"); !ok || len(w.List()) != 0 {
		t.Fatalf("remove a: %v %v", ok, w.List())
	}
}

type fakeClusterer struct {
	changed []model.Event
	err     error
	loaded  bool
}

func (c *fakeClusterer) Add(context.Context, []model.Article) ([]model.Event, []model.Event, error) {
	return c.changed, nil, c.err
}
func (c *fakeClusterer) Load(context.Context) error { c.loaded = true; return nil }

func TestWrap(t *testing.T) {
	f := &fakeEvents{}
	w, h := newWatcher(t, f, NewMemory())
	w.Add(ctx, Watch{Name: "m", Query: "MiCA"})
	inner := &fakeClusterer{changed: []model.Event{{ID: 1, Title: "MiCA", Sources: 3}}}
	f.events = inner.changed
	c := Wrap(inner, w)
	if err := c.Load(ctx); err != nil || !inner.loaded {
		t.Fatal("load not passed")
	}
	if changed, _, err := c.Add(ctx, nil); err != nil || len(changed) != 1 {
		t.Fatalf("add: %v %v", changed, err)
	}
	if len(h.calls["m"]) != 1 {
		t.Fatalf("heard %v", h.calls)
	}
	if evs, err := c.Refresh(ctx); evs != nil || err != nil {
		t.Fatalf("refresh %v %v", evs, err)
	}
	// Without a watcher it only passes through.
	if _, _, err := Wrap(inner, nil).Add(ctx, nil); err != nil {
		t.Fatal(err)
	}
}
