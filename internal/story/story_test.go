package story

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

var ctx = context.Background()

// fakeStore keeps everything in memory.
type fakeStore struct {
	events  []model.Event
	entries map[int64]Entry
	lines   map[int64]Line
	nextID  int64
}

func newFake() *fakeStore {
	return &fakeStore{entries: map[int64]Entry{}, lines: map[int64]Line{}}
}

func (f *fakeStore) ActiveEvents(_ context.Context, since time.Time) ([]model.Event, error) {
	var out []model.Event
	for _, e := range f.events {
		if !e.LastSeen.Before(since) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) StoryEntries(_ context.Context, since time.Time, centroids bool) ([]Entry, error) {
	var out []Entry
	for _, e := range f.entries {
		if !e.LastSeen.Before(since) {
			if !centroids {
				e.Centroid = nil
			}
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Entry) int { return cmp.Compare(a.EventID, b.EventID) })
	return out, nil
}

func (f *fakeStore) SaveStoryEntries(_ context.Context, es []Entry) error {
	for _, e := range es {
		f.entries[e.EventID] = e
	}
	return nil
}

func (f *fakeStore) SaveStoryline(_ context.Context, l *Line) error {
	if l.ID == 0 {
		f.nextID++
		l.ID = f.nextID
	}
	f.lines[l.ID] = *l
	return nil
}

func (f *fakeStore) Storylines(_ context.Context, since time.Time) ([]Line, error) {
	var out []Line
	for _, l := range f.lines {
		if !l.LastSeen.Before(since) {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakeStore) Storyline(_ context.Context, id int64) (Line, []Entry, error) {
	l, ok := f.lines[id]
	if !ok {
		return Line{}, nil, errors.New("not found")
	}
	var es []Entry
	for _, e := range f.entries {
		if e.StoryID == id {
			e.Centroid = nil
			es = append(es, e)
		}
	}
	slices.SortFunc(es, func(a, b Entry) int { return a.FirstSeen.Compare(b.FirstSeen) })
	return l, es, nil
}

func (f *fakeStore) PruneStories(_ context.Context, before time.Time) error {
	for id, l := range f.lines {
		if l.LastSeen.Before(before) {
			delete(f.lines, id)
			for k, e := range f.entries {
				if e.StoryID == id {
					delete(f.entries, k)
				}
			}
		}
	}
	return nil
}

var t0 = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

// vec is a unit vector along axis i, tilted by w along axis j: controlled
// cosines (cos = 1/sqrt(1+w²) between vec(i,j,w) and vec(i,·,0)).
func vec(i, j int, w float32) []float32 {
	v := make([]float32, 8)
	v[i] = 1
	if j >= 0 {
		v[j] = w
	}
	return v
}

func ev(id int64, title string, sources int, c []float32, places []string, first time.Time) model.Event {
	return model.Event{ID: id, Title: title, Topic: "geopolitics", Sources: sources, Centroid: c, Places: places,
		Countries: []string{"FR", "GB"}, FirstSeen: first, LastSeen: first.Add(6 * time.Hour)}
}

func linker(f *fakeStore, now *time.Time) *Linker {
	// No centring with so few events: the cosines are the ones written here.
	return NewLinker(Options{Store: f, Now: func() time.Time { return *now }})
}

func TestLinkSeedsJoinsAndSkips(t *testing.T) {
	f := newFake()
	now := t0
	f.events = []model.Event{
		ev(1, "War: day one", 12, vec(0, -1, 0), []string{"UA", "RU"}, t0.Add(-10*time.Hour)),
		ev(2, "War: talks", 4, vec(0, 1, 0.5), []string{"UA"}, t0.Add(-5*time.Hour)),     // cos 0.89: joins
		ev(3, "Elections", 9, vec(2, -1, 0), []string{"FR"}, t0.Add(-3*time.Hour)),       // far: seeds
		ev(4, "Small far story", 5, vec(4, -1, 0), []string{"JP"}, t0.Add(-2*time.Hour)), // far, small: skipped
		ev(5, "Too few outlets", 2, vec(0, -1, 0), []string{"UA"}, t0.Add(-time.Hour)),   // under MinSources
		ev(6, "War elsewhere", 4, vec(0, 1, 0.1), []string{"BR"}, t0.Add(-time.Hour)),    // close but no shared place
		ev(7, "Borderline", 4, vec(2, 3, 1.4), []string{"FR"}, t0.Add(-time.Hour)),       // cos 0.58 < 0.6
		ev(8, "No places", 3, vec(2, 3, 0.3), nil, t0.Add(-time.Hour)),                   // unknown places: joins
	}
	n, err := linker(f, &now).Link(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("saved %d entries, want 4: %+v", n, f.entries)
	}
	war, el := f.entries[1].StoryID, f.entries[3].StoryID
	if war == 0 || el == 0 || war == el || f.entries[2].StoryID != war || f.entries[8].StoryID != el {
		t.Fatalf("links %+v", f.entries)
	}
	for _, id := range []int64{4, 5, 6, 7} {
		if _, ok := f.entries[id]; ok {
			t.Errorf("event %d linked", id)
		}
	}
	l := f.lines[war]
	if l.Events != 2 || l.Sources != 16 || l.Title != "War: day one" || l.Topic != "geopolitics" || !l.FirstSeen.Equal(t0.Add(-10*time.Hour)) {
		t.Fatalf("war line %+v", l)
	}

	// The next pass is idempotent: same links, sources updated, no new line.
	f.events[1].Sources = 20
	if _, err := linker(f, &now).Link(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.lines) != 2 || f.lines[war].Sources != 32 || f.lines[war].Title != "War: talks" || f.lines[war].Events != 2 {
		t.Fatalf("after second pass: %+v", f.lines)
	}
}

// Days later, a new event of the same story joins its storyline even after
// the first events left the active window.
func TestLinkAcrossDays(t *testing.T) {
	f := newFake()
	now := t0
	f.events = []model.Event{ev(1, "Strike begins", 10, vec(1, -1, 0), []string{"FR"}, t0.Add(-time.Hour))}
	if _, err := linker(f, &now).Link(ctx); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(4 * Day)
	f.events = []model.Event{ev(2, "Strike, day five", 3, vec(1, 2, 0.4), []string{"FR"}, now.Add(-2*time.Hour))}
	if _, err := linker(f, &now).Link(ctx); err != nil {
		t.Fatal(err)
	}
	if f.entries[2].StoryID != f.entries[1].StoryID || len(f.lines) != 1 {
		t.Fatalf("entries %+v lines %+v", f.entries, f.lines)
	}
	l := f.lines[1]
	if DayOf(l, now) != 5 || l.Events != 2 {
		t.Fatalf("line %+v day %d", l, DayOf(l, now))
	}
	// Quiet past Keep: pruned.
	now = now.Add(61 * Day)
	f.events = nil
	if _, err := linker(f, &now).Link(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.lines) != 0 || len(f.entries) != 0 {
		t.Fatalf("not pruned: %+v %+v", f.lines, f.entries)
	}
}

// Centring removes the direction every event shares: two events that only
// share it do not link, two that share more do.
func TestLinkCentres(t *testing.T) {
	f := newFake()
	now := t0
	common := func(i int) []float32 { // 0.8 along axis 7, the "news" direction, plus a story axis
		v := make([]float32, 8)
		v[7], v[i] = 0.8, 0.6
		return v
	}
	for i := range 6 {
		f.events = append(f.events, ev(int64(i+1), "story", 10, common(i), nil, t0.Add(-time.Duration(10-i)*time.Hour)))
	}
	// Raw cosines between them are 0.64: above the threshold without centring.
	if _, err := NewLinker(Options{Store: f, Now: func() time.Time { return now }, MinCentre: 3}).Link(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.lines) != 6 {
		t.Fatalf("centred: %d lines, want 6", len(f.lines))
	}
	g := newFake()
	g.events = f.events
	if _, err := NewLinker(Options{Store: g, Now: func() time.Time { return now }, MinCentre: 100}).Link(ctx); err != nil {
		t.Fatal(err)
	}
	if len(g.lines) != 1 {
		t.Fatalf("raw: %d lines, want 1", len(g.lines))
	}
}

func TestDailyTrendActivity(t *testing.T) {
	now := time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC) // a morning: today has 8 hours
	at := func(h int, n int) Entry { return Entry{FirstSeen: now.Add(-time.Duration(h) * time.Hour), Sources: n} }
	l := Line{FirstSeen: now.Add(-5 * Day)}
	es := []Entry{at(100, 10), at(50, 10), at(30, 10), at(20, 4), at(2, 3)}
	if got := Daily(es, now, 6); !slices.Equal(got, []int{0, 10, 0, 10, 14, 3}) {
		t.Fatalf("daily %v", got)
	}
	// last 24h: 7; the two days before: 20, mean 10 → steady.
	if got := Trend(l, es, now); got != Steady {
		t.Fatalf("trend %s", got)
	}
	if got := Activity(es, now); got != 7+10.0/2 {
		t.Fatalf("activity %v", got)
	}
	if got := Trend(l, append(es, at(1, 20)), now); got != Rising {
		t.Fatalf("trend %s, want rising", got)
	}
	if got := Trend(l, es[:3], now); got != Fading {
		t.Fatalf("trend %s, want fading", got)
	}
	if got := Trend(Line{FirstSeen: now.Add(-20 * time.Hour)}, es, now); got != New {
		t.Fatalf("trend %s, want new", got)
	}
	if DayOf(l, now) != 6 {
		t.Fatalf("day %d", DayOf(l, now))
	}
}

// A long-lived event's outlets spread over its life: still growing, its
// storyline is not fading.
func TestSpread(t *testing.T) {
	now := time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC)
	e := Entry{FirstSeen: now.Add(-48 * time.Hour), LastSeen: now, Sources: 48}
	if got := Window([]Entry{e}, now, 0, Day); got != 24 {
		t.Fatalf("last 24h %v", got)
	}
	if got := Trend(Line{FirstSeen: e.FirstSeen}, []Entry{e}, now); got != Steady {
		t.Fatalf("trend %s", got)
	}
	if got := Daily([]Entry{e}, now, 3); !slices.Equal(got, []int{16, 24, 8}) {
		t.Fatalf("daily %v", got)
	}
	// Seen until later than now: counted up to now only.
	e.LastSeen = now.Add(48 * time.Hour)
	if got := Window([]Entry{e}, now, 0, 3*Day); got != 48 {
		t.Fatalf("window %v", got)
	}
	if DayOf(Line{FirstSeen: now.Add(-9 * time.Hour)}, now) != 2 {
		t.Fatal("yesterday 23:00 is day 2")
	}
}
