package cluster

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

var t0 = time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)

type rig struct {
	st  *fakeStore
	emb *fakeEmbedder
	c   *Clusterer
	now time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{st: newFakeStore(), emb: newFakeEmbedder(), now: t0}
	r.c = New(r.st, r.emb, Options{Threshold: 0.8, MergeThreshold: 0.95, Now: func() time.Time { return r.now }})
	return r
}

// add stores the articles and clusters them.
func (r *rig) add(t *testing.T, arts ...model.Article) (changed, risen []model.Event) {
	t.Helper()
	stored, err := r.st.AddArticles(context.Background(), arts)
	if err != nil {
		t.Fatal(err)
	}
	changed, risen, err = r.c.Add(context.Background(), stored)
	if err != nil {
		t.Fatal(err)
	}
	return changed, risen
}

// art registers a headline with its vector and returns an article.
func (r *rig) art(title string, vec []float32, source, country, lang string, at time.Time) model.Article {
	r.emb.vecs[title] = vec
	return model.Article{Title: title, Source: source, Country: country, Lang: lang,
		URL: "https://" + source + "/" + title, Published: at, Fetched: at}
}

func (r *rig) eventOf(t *testing.T, title string) int64 {
	t.Helper()
	for _, a := range r.st.articles {
		if a.Title == title {
			return a.EventID
		}
	}
	t.Fatalf("no article %q", title)
	return 0
}

func TestAssignAndNewEvent(t *testing.T) {
	r := newRig(t)
	r.now = t0.Add(10 * time.Minute)
	quake := mix(11, 1, model7(), 0.3)
	changed, _ := r.add(t,
		r.art("Séisme au Japon", quake, "lemonde.fr", "FR", "fr", t0),
		r.art("日本沖でM7の地震", mix(11, 1, 12, 0.2, 7, 0.3), "nhk.or.jp", "JP", "ja", t0.Add(time.Minute)),
		r.art("Apple unveils new iPhone", mix(13, 1, 3, 0.4), "theverge.com", "US", "en", t0.Add(2*time.Minute)),
	)
	if len(changed) != 2 {
		t.Fatalf("%d events changed, want 2", len(changed))
	}
	q, a := r.eventOf(t, "Séisme au Japon"), r.eventOf(t, "日本沖でM7の地震")
	if q == 0 || q != a {
		t.Fatalf("quake articles in events %d and %d", q, a)
	}
	if p := r.eventOf(t, "Apple unveils new iPhone"); p == q || p == 0 {
		t.Fatalf("iPhone in event %d", p)
	}
	e := r.st.events[q]
	if e.Articles != 2 || e.Sources != 2 || !slices.Equal(e.Countries, []string{"FR", "JP"}) ||
		!slices.Equal(e.Langs, []string{"fr", "ja"}) {
		t.Fatalf("event %+v", e)
	}
	if e.Title != "Séisme au Japon" { // French wins over the other central headline
		t.Fatalf("title %q", e.Title)
	}
	if !e.FirstSeen.Equal(t0) || !e.LastSeen.Equal(t0.Add(time.Minute)) {
		t.Fatalf("seen %v - %v", e.FirstSeen, e.LastSeen)
	}
	if e.Topic != "climate" { // closest prototype (axis 6 is climate)
		t.Fatalf("topic %q", e.Topic)
	}
	if p := r.st.events[r.eventOf(t, "Apple unveils new iPhone")]; p.Topic != "tech" {
		t.Fatalf("iPhone topic %q", p.Topic)
	}
}

func model7() float32 { return float32(slices.Index(model.Topics, "climate")) }

func TestEventLeavesAfterWindow(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1)
	r.add(t, r.art("first", v, "a.example.org", "", "en", t0))
	r.now = t0.Add(49 * time.Hour)
	r.add(t, r.art("second", v, "b.example.org", "", "en", r.now))
	if r.eventOf(t, "first") == r.eventOf(t, "second") {
		t.Fatal("an expired event was joined")
	}
	if len(r.c.events) != 1 {
		t.Fatalf("%d events in memory", len(r.c.events))
	}
}

func TestOneOutletRepeatingItself(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1)
	var arts []model.Article
	for i := range 10 {
		arts = append(arts, r.art(fmt.Sprintf("spam %d", i), v, "spam.example.org", "US", "en", t0.Add(time.Duration(i)*time.Minute)))
	}
	_, risen := r.add(t, arts...)
	e := r.st.events[r.eventOf(t, "spam 0")]
	if e.Articles != 10 || e.Sources != 1 || e.Rising || len(risen) != 0 {
		t.Fatalf("event %+v risen %d", e, len(risen))
	}
	if want := Score(1, 1, 1, 0, 12*time.Hour); e.Score != want {
		t.Fatalf("score %v, want %v", e.Score, want)
	}
}

func TestRisingOnce(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1)
	// A slow story: one outlet an hour for five hours.
	for h := range 5 {
		r.now = t0.Add(time.Duration(h) * time.Hour)
		_, risen := r.add(t, r.art(fmt.Sprintf("slow %d", h), v, fmt.Sprintf("s%d.example.org", h), "FR", "fr", r.now))
		if len(risen) != 0 {
			t.Fatalf("hour %d: rising", h)
		}
	}
	// Then six outlets in half an hour: rising, reported once.
	var reports int
	for i := range 6 {
		r.now = t0.Add(5*time.Hour + time.Duration(i)*5*time.Minute)
		_, risen := r.add(t, r.art(fmt.Sprintf("burst %d", i), v, fmt.Sprintf("b%d.example.org", i), "US", "en", r.now))
		reports += len(risen)
		if i < 4 && len(risen) != 0 {
			t.Fatalf("rising with %d outlets", i+1)
		}
	}
	if reports != 1 {
		t.Fatalf("reported rising %d times", reports)
	}
	// The burst ends: Refresh turns it off and saves it.
	r.now = r.now.Add(2 * time.Hour)
	changed, err := r.c.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].Rising {
		t.Fatalf("refresh: %+v", changed)
	}
}

func TestNewEventAlreadyWide(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1)
	var arts []model.Article
	for i := range 5 {
		arts = append(arts, r.art(fmt.Sprintf("wide %d", i), v, fmt.Sprintf("w%d.example.org", i), "", "en", t0))
	}
	_, risen := r.add(t, arts...)
	if len(risen) != 1 {
		t.Fatalf("%d risen", len(risen))
	}
}

func TestTopicHintVote(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1, float32(slices.Index(model.Topics, "tech")), 0.5) // looks like tech
	a := r.art("one", v, "a.example.org", "", "en", t0)
	b := r.art("two", v, "b.example.org", "", "en", t0)
	c := r.art("three", v, "c.example.org", "", "en", t0)
	a.Topics, b.Topics, c.Topics = []string{"ai"}, []string{"ai", "science"}, []string{"not-a-topic"}
	r.add(t, a, b, c)
	// Three articles read as tech, two hints say ai: the text wins.
	if e := r.st.events[r.eventOf(t, "one")]; e.Topic != "tech" {
		t.Fatalf("topic %q, want tech", e.Topic)
	}
}

func TestScoreOrdering(t *testing.T) {
	h := 12 * time.Hour
	wide := Score(20, 8, 2, time.Hour, h)
	local := Score(20, 1, 2, time.Hour, h)
	small := Score(3, 1, 0, time.Hour, h)
	old := Score(20, 8, 0, 36*time.Hour, h)
	if !(wide > local && local > small && wide > old) {
		t.Fatalf("wide %.2f local %.2f small %.2f old %.2f", wide, local, small, old)
	}
	if Score(5, 2, 5, 0, h) <= Score(5, 2, 0, 0, h) {
		t.Fatal("a burst does not help")
	}
}

func TestLoadContinuesEvents(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1)
	r.add(t, r.art("before", v, "a.example.org", "FR", "fr", t0))
	r.now = t0.Add(time.Hour)
	c2 := New(r.st, r.emb, Options{Threshold: 0.8, Now: func() time.Time { return r.now }})
	if err := c2.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.c = c2
	r.add(t, r.art("after", v, "a.example.org", "FR", "fr", r.now), r.art("other", v, "b.example.org", "DE", "de", r.now))
	id := r.eventOf(t, "before")
	if r.eventOf(t, "after") != id || r.eventOf(t, "other") != id {
		t.Fatal("restart lost the event")
	}
	if e := r.st.events[id]; e.Articles != 3 || e.Sources != 2 || len(e.Countries) != 2 {
		t.Fatalf("event %+v", e)
	}
}

func TestText(t *testing.T) {
	for _, c := range []struct{ title, summary, want string }{
		{"Quake", "", "Quake"},
		{"Quake", "A strong quake hit. Many fled.", "Quake. A strong quake hit."},
		{"Quake", "Quake hits Japan", "Quake"},
		{"地震", "強い地震が発生した。津波警報。", "地震. 強い地震が発生した。"},
		{"Fed", "Rates rose 0.25 points today", "Fed. Rates rose 0.25 points today"},
	} {
		if got := Text(model.Article{Title: c.title, Summary: c.summary}); got != c.want {
			t.Errorf("Text(%q, %q) = %q, want %q", c.title, c.summary, got, c.want)
		}
	}
}

func TestConcurrentAdd(t *testing.T) {
	r := newRig(t)
	v := mix(11, 1)
	done := make(chan error)
	var batches [][]model.Article
	for g := range 4 {
		var arts []model.Article
		for i := range 5 {
			arts = append(arts, r.art(fmt.Sprintf("g%d-%d", g, i), v, fmt.Sprintf("s%d.example.org", g), "", "en", t0))
		}
		stored, _ := r.st.AddArticles(context.Background(), arts)
		batches = append(batches, stored)
	}
	for _, b := range batches {
		go func() { _, _, err := r.c.Add(context.Background(), b); done <- err }()
	}
	for range 4 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if e := r.st.events[r.eventOf(t, "g0-0")]; e.Articles != 20 || e.Sources != 4 {
		t.Fatalf("event %+v", e)
	}
}

// An event does not drift: an article close to the centroid but far from the
// event's first article starts an event of its own.
func TestNoDrift(t *testing.T) {
	r := newRig(t)
	a := r.art("a", []float32{1, 0}, "one.example.org", "FR", "fr", t0)
	b := r.art("b", []float32{0.85, 0.5268}, "two.example.org", "GB", "en", t0)
	c := r.art("c", []float32{0.7071, 0.7071}, "three.example.org", "US", "en", t0)
	r.add(t, a, b)
	r.add(t, c)
	if r.eventOf(t, "a") != r.eventOf(t, "b") {
		t.Fatal("a and b should share an event")
	}
	if r.eventOf(t, "c") == r.eventOf(t, "a") {
		t.Fatal("c drifted into a's event")
	}
}

// Within one language the bar is higher: two loosely alike headlines of one
// language stay apart, while the same pair across languages joins.
func TestSameLanguageBar(t *testing.T) {
	r := newRig(t)
	a := r.art("a", []float32{1, 0}, "one.example.org", "GR", "el", t0)
	b := r.art("b", []float32{0.85, 0.5268}, "two.example.org", "GR", "el", t0)
	c := r.art("c", []float32{0.85, -0.5268}, "three.example.org", "FR", "fr", t0)
	r.add(t, a)
	r.add(t, b, c)
	if r.eventOf(t, "b") == r.eventOf(t, "a") {
		t.Fatal("b joined a's event within one language at 0.85")
	}
	if r.eventOf(t, "c") != r.eventOf(t, "a") {
		t.Fatal("c should join a's event across languages at 0.85")
	}
}

func TestSyndicatedCopiesCountOnce(t *testing.T) {
	st := newFakeStore()
	c := New(st, embed.NewHash(256), Options{})
	now := time.Now()
	in := []model.Article{
		{URL: "https://a.example.org/1", Title: "Storm hits the coast, thousands without power", Source: "a.example.org", Country: "GB", Published: now},
		{URL: "https://b.example.org/1", Title: "Storm hits the coast, thousands without power", Source: "b.example.org", Country: "GB", Published: now},
		{URL: "https://c.example.org/1", Title: "Storm hits the coast; thousands without power!", Source: "c.example.org", Country: "GB", Published: now},
	}
	arts, _ := st.AddArticles(context.Background(), in)
	changed, _, err := c.Add(context.Background(), arts)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].Articles != 3 || changed[0].Sources != 1 {
		t.Fatalf("got %+v, want one event of 3 articles and 1 source", changed)
	}
}

// Two events whose centroids come close are one story: the younger is merged
// into the older, its articles move, and it is left empty and inactive.
func TestMergeSplitStory(t *testing.T) {
	r := newRig(t)
	r.c = New(r.st, r.emb, Options{Threshold: 0.8, MergeThreshold: 0.84, Now: func() time.Time { return r.now }})
	a := r.art("a", []float32{1, 0}, "one.example.org", "GR", "el", t0)
	a2 := r.art("a2", []float32{1, 0}, "three.example.org", "GR", "el", t0)
	b := r.art("b", []float32{0.85, 0.5268}, "two.example.org", "GR", "el", t0.Add(time.Minute))
	b2 := r.art("b2", []float32{0.85, 0.5268}, "four.example.org", "GR", "el", t0.Add(time.Minute))
	changed, _ := r.add(t, a, a2, b, b2)
	ea, eb := r.eventOf(t, "a"), r.eventOf(t, "b")
	if ea != eb {
		t.Fatalf("a in %d, b in %d: not merged", ea, eb)
	}
	var emptied bool
	for _, e := range changed {
		if e.ID != ea && e.Articles == 0 && e.Score == 0 {
			emptied = true
		}
	}
	if !emptied {
		t.Fatalf("the absorbed event was not saved empty: %+v", changed)
	}
	if e := r.st.events[ea]; e.Articles != 4 || e.Sources != 4 {
		t.Fatalf("kept event %+v", e)
	}
	if len(r.c.events) != 1 {
		t.Fatalf("%d active events, want 1", len(r.c.events))
	}
}

// The same wire headline run by outlets of several countries is a story
// travelling: every outlet counts, and it rises.
func TestWireHeadlineAcrossCountriesCounts(t *testing.T) {
	st := newFakeStore()
	c := New(st, embed.NewHash(256), Options{})
	now := time.Now()
	var in []model.Article
	for i, cc := range []string{"GB", "US", "FR", "DE", "IT", "ES", "JP", "BR"} {
		in = append(in, model.Article{URL: fmt.Sprintf("https://o%d.example.org/1", i),
			Title: "Strong earthquake strikes off the coast of Japan", Source: fmt.Sprintf("o%d.example.org", i),
			Country: cc, Lang: "en", Published: now})
	}
	arts, _ := st.AddArticles(context.Background(), in)
	changed, risen, err := c.Add(context.Background(), arts)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].Sources != 8 || len(changed[0].Countries) != 8 {
		t.Fatalf("got %+v, want one event of 8 sources in 8 countries", changed)
	}
	if len(risen) != 1 {
		t.Fatal("the wire story did not rise")
	}
}

// A newcomer close to an event's seed and centroid but to none of its other
// members does not join: two members must vouch for it.
func TestTwoMembersVouch(t *testing.T) {
	r := newRig(t)
	a := r.art("a", []float32{1, 0, 0}, "one.example.org", "FR", "fr", t0)
	b := r.art("b", []float32{0.8, 0.6, 0}, "two.example.org", "GB", "en", t0)
	d := r.art("d", []float32{0.9, 0, 0.4359}, "three.example.org", "DE", "de", t0)
	e := r.art("e", []float32{0.95, 0.2, 0.24}, "four.example.org", "IT", "it", t0)
	r.add(t, a, b)
	r.add(t, d)
	r.add(t, e)
	if r.eventOf(t, "b") != r.eventOf(t, "a") {
		t.Fatal("a and b should share an event")
	}
	if r.eventOf(t, "d") == r.eventOf(t, "a") {
		t.Fatal("d joined with only the seed agreeing")
	}
	if r.eventOf(t, "e") != r.eventOf(t, "a") {
		t.Fatal("e agrees with a and b and should join")
	}
}

// Memory stays bounded: lone events leave early, and past MaxActive the
// least covered go.
func TestExpireBoundsMemory(t *testing.T) {
	now := time.Now()
	c := &Clusterer{events: map[int64]*state{}, opts: Options{Window: 48 * time.Hour, LoneWindow: 6 * time.Hour, MaxActive: 2}}
	add := func(id int64, age time.Duration, sources int) {
		s := &state{ev: model.Event{ID: id, LastSeen: now.Add(-age)}, sources: map[string]bool{}}
		for i := range sources {
			s.sources[string(rune('a'+i))] = true
		}
		c.events[id] = s
	}
	add(1, 7*time.Hour, 1) // lone, too old
	add(2, 7*time.Hour, 3)
	add(3, time.Hour, 1)
	add(4, time.Hour, 2)
	c.expire(now)
	if len(c.events) != 2 || c.events[2] == nil || c.events[4] == nil {
		t.Fatalf("kept %v", c.events)
	}
}
