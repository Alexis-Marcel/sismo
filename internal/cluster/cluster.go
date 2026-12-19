package cluster

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// DefaultThreshold is the cosine similarity an article needs to join an event
// with a multilingual sentence model. It was set from similarities measured
// with paraphrase-multilingual (Ollama) on headline pairs: the same story told
// in two languages scored 0.73 to 0.92 (Japanese against English, the
// hardest, 0.73), different stories on the same subject 0.29 to 0.57 (two
// earthquakes in two countries, 0.57; iPhone against Galaxy launch, 0.52).
// 0.65 sits in the middle of that gap. With a summary sentence added (as Text
// does) the gap widens: 0.77 and above for one story, 0.56 and below for
// different ones. bge-m3 has no such gap on short
// headlines (0.60 for one story in Japanese and English, 0.71 for iPhone
// against Galaxy): at 0.65 it merges those two launches and splits the
// Japanese headline when it arrives before the French one.
const DefaultThreshold = 0.65

// HashThreshold suits embed.NewHash, which only sees shared words: the same
// headline lightly reworded (wire copy republished) scores about 0.8, while
// different stories worded alike reach 0.64 ("Séisme de magnitude 7 au large
// du Japon" against "Séisme de magnitude 6 en Turquie"). Looser paraphrases
// (0.4 to 0.5) stay apart: the hash embedder merges little, never across
// languages.
const HashThreshold = 0.7

// ThresholdFor returns the default threshold for an embedder, by its name.
func ThresholdFor(embedderName string) float64 {
	if strings.HasPrefix(embedderName, "hash") {
		return HashThreshold
	}
	return DefaultThreshold
}

// Options tune the clusterer. Zero values take the defaults.
type Options struct {
	Threshold      float64          // cosine to join an event (ThresholdFor the embedder)
	Window         time.Duration    // an event not seen for this long leaves the index (48h)
	LoneWindow     time.Duration    // an event of one outlet not joined for this long leaves the index (6h)
	HalfLife       time.Duration    // score halves when an event is not seen for this long (12h)
	MergeThreshold float64          // centroid cosine from which two events are merged (DefaultMergeThreshold)
	SeedSlack      float64          // an article may be this much less similar to the seed than Threshold (0.05)
	SameLangBar    float64          // and must be this much more when in the seed's language (0.1)
	RisingSources  int              // distinct outlets in the last hour to be rising (5)
	RisingFactor   float64          // and this times the previous hours' rate (3)
	Now            func() time.Time // clock, for tests (time.Now)
	// MeansPath is a file keeping the running means vectors are centred
	// with, read by Load and written after each Add; "" keeps them in
	// memory only (a restart then compares raw vectors with the reloaded,
	// centred centroids until enough articles arrived).
	MeansPath string
}

func (o *Options) defaults(emb model.Embedder) {
	if o.Threshold <= 0 {
		o.Threshold = ThresholdFor(emb.Name())
	}
	if o.MergeThreshold <= 0 {
		o.MergeThreshold = DefaultMergeThreshold
	}
	if o.SeedSlack <= 0 {
		o.SeedSlack = seedSlack
	}
	if o.SameLangBar <= 0 {
		o.SameLangBar = sameLangBar
	}
	if o.LoneWindow <= 0 {
		o.LoneWindow = 6 * time.Hour
	}
	if o.Window <= 0 {
		o.Window = 48 * time.Hour
	}
	if o.HalfLife <= 0 {
		o.HalfLife = 12 * time.Hour
	}
	if o.RisingSources <= 0 {
		o.RisingSources = 5
	}
	if o.RisingFactor <= 0 {
		o.RisingFactor = 3
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

// Store is what the clusterer keeps its state in: a model.Store with the
// clustering tables of internal/store (article vectors, the event index).
// *store.Store is one.
type Store interface {
	model.Store
	Batch(ctx context.Context, fn func(context.Context) error) error
	SaveVectors(ctx context.Context, vs []store.Vector) error
	Vectors(ctx context.Context, ids []int64) (map[int64]store.Member, error)
	Members(ctx context.Context, eventID int64, limit int) ([]store.Member, error)
	EachMember(ctx context.Context, eventID int64, fn func(a model.Article, topic string) error) error
	AssignAll(ctx context.Context, to map[int64]int64) error
	MoveArticles(ctx context.Context, from, to int64) error
	SaveIndex(ctx context.Context, es []store.IndexEntry) error
	DropIndex(ctx context.Context, ids []int64) error
	PruneIndex(ctx context.Context, before, loneBefore time.Time) error
	IndexSize(ctx context.Context) (int, error)
	ScanIndex(ctx context.Context, since time.Time, minArticles int, fn func(id int64, sketch []byte)) error
	Indexed(ctx context.Context, ids []int64) ([]store.Indexed, error)
	IndexPage(ctx context.Context, after int64, limit int) ([]store.Indexed, error)
	EventsPage(ctx context.Context, since time.Time, after int64, limit int) ([]model.Event, error)
	UpdateScores(ctx context.Context, es []model.Event) error
	RecentTitles(ctx context.Context, since time.Time, limit int, fn func(source, title string)) error
}

var _ Store = (*store.Store)(nil)

// errNoState is returned when the store given to New cannot keep the
// clusterer's state.
var errNoState = errors.New("cluster: the store keeps no clustering state (want a *store.Store)")

// Clusterer assigns articles to events. It keeps no event in memory between
// batches: the store holds the state, and a batch reads only the events its
// articles may join (see index.go). It is safe for concurrent use; batches
// run one at a time.
type Clusterer struct {
	st   Store
	emb  model.Embedder
	opts Options

	mu      sync.Mutex
	protos  map[string][]float32 // topic prototypes, embedded once
	cprotos map[string][]float32 // the prototypes centred like the articles
	affixes affixes              // outlets' title frames, stripped before embedding
	space   space                // the means removed from vectors before comparing them
}

// state is an event while a batch works on it: read from the store when the
// batch first needs it, written back at the batch's end, then forgotten.
type state struct {
	ev       model.Event // Centroid is the normalised sum of the member vectors
	norm     float64     // the length of that sum
	seed     []float32   // the first member's vector; nil: not read yet
	seedID   int64       // the first member, 0 when unknown (the centroid serves)
	seedLang string      // the first member's language, "" when unknown
	members  []member    // the first maxMembers members' vectors, to vouch for newcomers
	loaded   bool        // members read from the store
	titleID  int64       // the article whose headline is the title, 0 when unknown
	heads    []candidate // headlines that joined in this batch
	isNew    bool        // created by this batch
	rising   bool        // rising before this batch
	indexed  bool        // open to newcomers (not generic, within the window)
}

// member is an article's centred vector and language, kept to check that a
// newcomer agrees with more than one article of the event.
type member struct {
	vec  []float32
	lang string
}

// maxMembers bounds the member vectors read per event.
const maxMembers = 32

type arrival struct {
	at     time.Time
	source string
}

type candidate struct {
	id          int64
	title, lang string
	vec         []float32 // nil for a headline whose vector is unknown
}

// New returns a clusterer saving its events and its state in st, which must
// be a Store (the SQLite store is); with another, Load and Add fail.
func New(st model.Store, emb model.Embedder, opts Options) *Clusterer {
	opts.defaults(emb)
	s, _ := st.(Store)
	return &Clusterer{st: s, emb: emb, opts: opts}
}

// Load reads the running means back, relearns the outlets' title frames from
// the recent articles, and builds the event index from the active events'
// centroids when it is empty (a database from before the index).
func (c *Clusterer) Load(ctx context.Context) error {
	if c.st == nil {
		return errNoState
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.opts.Now()
	if c.opts.MeansPath != "" {
		if err := c.space.load(c.opts.MeansPath); err != nil {
			return fmt.Errorf("cluster: load means: %w", err)
		}
	}
	err := c.st.RecentTitles(ctx, now.Add(-c.opts.Window), maxAffixes/4, func(source, title string) {
		c.affixes.observe(source, title)
	})
	if err != nil {
		return fmt.Errorf("cluster: load titles: %w", err)
	}
	n, err := c.st.IndexSize(ctx)
	if err != nil || n > 0 {
		return err
	}
	return c.rebuild(ctx, now)
}

// rebuild indexes the active events from their stored centroids: each counts
// as many identical members as it has articles, its centroid stands for its
// seed and its members are unknown, as the in-memory clusterer reloaded them.
func (c *Clusterer) rebuild(ctx context.Context, now time.Time) error {
	var after int64
	for {
		evs, err := c.st.EventsPage(ctx, now.Add(-c.opts.Window), after, 1000)
		if err != nil || len(evs) == 0 {
			return err
		}
		var es []store.IndexEntry
		for _, e := range evs {
			after = e.ID
			lone := e.Sources <= 1
			if len(e.Centroid) == 0 || e.Articles == 0 || (lone && now.Sub(e.LastSeen) >= c.opts.LoneWindow) {
				continue
			}
			es = append(es, store.IndexEntry{EventID: e.ID, LastSeen: e.LastSeen, Lone: lone, Articles: e.Articles,
				Norm: float64(e.Articles), Sketch: sketch(e.Centroid)})
		}
		if err := c.st.SaveIndex(ctx, es); err != nil {
			return fmt.Errorf("cluster: rebuild index: %w", err)
		}
	}
}

// fromIndex is the state of an indexed event.
func fromIndex(x store.Indexed) *state {
	s := &state{ev: x.Event, norm: x.Entry.Norm, seedID: x.Entry.SeedID, seedLang: x.Entry.SeedLang,
		titleID: x.Entry.TitleID, rising: x.Event.Rising, indexed: true}
	if s.norm <= 0 {
		s.norm = float64(max(s.ev.Articles, 1))
	}
	return s
}

// tally is what an event's articles say, read back from the store: outlets,
// countries, languages, places, topic hints and votes, arrivals.
type tally struct {
	sources   map[string]bool
	copies    map[string]string // normalised title and country -> the first outlet that ran it
	countries map[string]bool
	langs     map[string]bool
	places    map[string]int
	hints     map[string]int // topic hints of the articles
	votes     map[string]int // the topic prototype nearest to each article
	arrivals  []arrival      // within the window, for velocity and rising
}

func newTally() *tally {
	return &tally{sources: map[string]bool{}, copies: map[string]string{}, countries: map[string]bool{}, langs: map[string]bool{},
		places: map[string]int{}, hints: map[string]int{}, votes: map[string]int{}}
}

// note records an article's outlet, country, language, places, hints, vote
// and arrival. A syndicated copy (a title another outlet of the same country
// already ran in the event) counts as that outlet: a local chain republishing
// one story is one voice. The same wire headline run in several countries is
// a story travelling, and each outlet counts.
func (t *tally) note(a model.Article, vote string, now time.Time, window time.Duration) {
	src := a.Source
	if k := letters(a.Title); k != "" {
		k += "\x00" + strings.ToUpper(a.Country)
		if first, ok := t.copies[k]; ok {
			src = first
		} else {
			t.copies[k] = src
		}
	}
	if src != "" {
		t.sources[src] = true
	}
	if a.Country != "" {
		t.countries[strings.ToUpper(a.Country)] = true
	}
	if a.Lang != "" {
		t.langs[strings.ToLower(a.Lang)] = true
	}
	for _, p := range a.Places {
		t.places[strings.ToUpper(p)]++
	}
	for _, h := range a.Topics {
		if slices.Contains(model.Topics, h) {
			t.hints[h]++
		}
	}
	if vote != "" {
		t.votes[vote]++
	}
	at := articleTime(a, now)
	if now.Sub(at) < window {
		t.arrivals = append(t.arrivals, arrival{at: at, source: src})
	}
}

// tally reads an event's articles back from the store.
func (c *Clusterer) tally(ctx context.Context, id int64, now time.Time) (*tally, error) {
	t := newTally()
	err := c.st.EachMember(ctx, id, func(a model.Article, vote string) error {
		t.note(a, vote, now, c.opts.Window)
		return nil
	})
	return t, err
}

// articleTime is when the article appeared: published, else fetched, never
// in the future.
func articleTime(a model.Article, now time.Time) time.Time {
	t := a.Published
	if t.IsZero() {
		t = a.Fetched
	}
	if t.IsZero() || t.After(now) {
		t = now
	}
	return t
}

// Text is what is embedded for an article: its title and the first sentence
// of its summary.
func Text(a model.Article) string {
	t := strings.TrimSpace(a.Title)
	s := firstSentence(a.Summary)
	if s == "" || strings.EqualFold(s, t) || strings.HasPrefix(s, t) {
		return t
	}
	return t + ". " + s
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	for i, c := range r {
		if c == '。' || c == '！' || c == '？' ||
			((c == '.' || c == '!' || c == '?') && (i+1 == len(r) || r[i+1] == ' ')) {
			r = r[:i+1]
			break
		}
	}
	if len(r) > 200 {
		r = r[:200]
	}
	return strings.TrimSpace(string(r))
}

// Add assigns the articles to events, saves the events and the assignments,
// and returns the events that changed and those that just became rising.
// Articles should carry their store ID; one without is clustered but not
// assigned in the store (nor counted in its event's outlets).
func (c *Clusterer) Add(ctx context.Context, arts []model.Article) (changed, risen []model.Event, err error) {
	if len(arts) == 0 {
		return nil, nil, nil
	}
	if c.st == nil {
		return nil, nil, errNoState
	}
	if err := c.loadProtos(ctx); err != nil {
		return nil, nil, err
	}
	texts := make([]string, len(arts))
	c.mu.Lock()
	for _, a := range arts {
		c.affixes.observe(a.Source, a.Title)
	}
	for i, a := range arts {
		a.Title = c.affixes.strip(a.Source, a.Title)
		texts[i] = Text(a)
	}
	c.mu.Unlock()
	vecs, err := c.emb.Embed(ctx, texts)
	if err != nil {
		c.mu.Lock()
		for _, a := range arts {
			c.affixes.unobserve(a.Source, a.Title)
		}
		c.mu.Unlock()
		return nil, nil, fmt.Errorf("cluster: embed: %w", err)
	}
	if len(vecs) != len(arts) {
		return nil, nil, fmt.Errorf("cluster: %d vectors for %d articles", len(vecs), len(arts))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	err = c.st.Batch(ctx, func(ctx context.Context) error {
		changed, risen, err = c.add(ctx, arts, vecs)
		return err
	})
	return changed, risen, err
}

// batch is what one Add works on.
type batch struct {
	touched map[int64]*state // events joined or created
	near    map[int64]*state // events read that reached the bar for an article
}

func (c *Clusterer) add(ctx context.Context, arts []model.Article, vecs [][]float32) (changed, risen []model.Event, err error) {
	now := c.opts.Now()
	order := make([]int, len(arts))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return articleTime(arts[order[i]], now).Before(articleTime(arts[order[j]], now))
	})
	if err := c.st.PruneIndex(ctx, now.Add(-c.opts.Window), now.Add(-c.opts.LoneWindow)); err != nil {
		return nil, nil, fmt.Errorf("cluster: prune index: %w", err)
	}
	generic := make([]bool, len(vecs))
	for i, v := range vecs {
		vecs[i] = embed.Normalize(v)
		c.space.add(vecs[i], strings.ToLower(arts[i].Lang))
	}
	c.space.update()
	if c.opts.MeansPath != "" {
		if err := c.space.save(c.opts.MeansPath); err != nil {
			return nil, nil, fmt.Errorf("cluster: save means: %w", err)
		}
	}
	c.centreProtos()
	for i, v := range vecs {
		generic[i] = c.space.generic(v)
		vecs[i] = c.space.center(v, strings.ToLower(arts[i].Lang))
	}

	// One pass over the index finds each article's candidates.
	qs := make([]*query, len(arts))
	var scan []*query
	for i, v := range vecs {
		if !generic[i] {
			qs[i] = &query{sketch: sketch(v), cut: cutFor(c.opts.Threshold)}
			scan = append(scan, qs[i])
		}
	}
	if err := c.scan(ctx, scan, now.Add(-c.opts.Window), 1); err != nil {
		return nil, nil, fmt.Errorf("cluster: scan index: %w", err)
	}

	b := &batch{touched: map[int64]*state{}, near: map[int64]*state{}}
	assign := map[int64]int64{}
	var saved []store.Vector
	for _, i := range order {
		a, v := arts[i], vecs[i]
		lang := strings.ToLower(a.Lang)
		var s *state
		if !generic[i] {
			if s, err = c.nearest(ctx, b, qs[i], v, lang, now); err != nil {
				return nil, nil, err
			}
		}
		if s == nil { // a new event, saved once it has its first article
			s = &state{isNew: true, loaded: true}
			s.join(a, v, now)
			s.ev.Title = strings.TrimSpace(a.Title)
			if err := c.st.SaveEvent(ctx, &s.ev); err != nil {
				return nil, nil, fmt.Errorf("cluster: save event: %w", err)
			}
			// A generic article stays alone: what is close to everything
			// would gather anything.
			s.indexed = !generic[i] && now.Sub(s.ev.LastSeen) < c.opts.Window
		} else {
			if err := c.loadMembers(ctx, s); err != nil {
				return nil, nil, err
			}
			s.join(a, v, now)
		}
		b.touched[s.ev.ID] = s
		if a.ID != 0 {
			assign[a.ID] = s.ev.ID
			saved = append(saved, store.Vector{ArticleID: a.ID, Topic: c.nearestTopic(v), Vec: v})
		}
	}
	if err := c.st.SaveVectors(ctx, saved); err != nil {
		return nil, nil, fmt.Errorf("cluster: save vectors: %w", err)
	}
	if err := c.st.AssignAll(ctx, assign); err != nil {
		return nil, nil, fmt.Errorf("cluster: assign: %w", err)
	}

	gone, err := c.mergeTouched(ctx, b, now)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range gone {
		changed = append(changed, s.ev)
	}
	ids := make([]int64, 0, len(b.touched))
	for id := range b.touched {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var index []store.IndexEntry
	for _, id := range ids {
		s := b.touched[id]
		was := s.rising && !s.isNew
		if err := c.settle(ctx, s, now); err != nil {
			return nil, nil, err
		}
		if err := c.st.SaveEvent(ctx, &s.ev); err != nil {
			return nil, nil, fmt.Errorf("cluster: save event: %w", err)
		}
		if s.indexed {
			index = append(index, s.entry())
		}
		changed = append(changed, s.snapshot())
		if s.ev.Rising && !was {
			risen = append(risen, s.snapshot())
		}
	}
	if err := c.st.SaveIndex(ctx, index); err != nil {
		return nil, nil, fmt.Errorf("cluster: save index: %w", err)
	}
	return changed, risen, nil
}

// entry is the event's index entry.
func (s *state) entry() store.IndexEntry {
	return store.IndexEntry{EventID: s.ev.ID, LastSeen: s.ev.LastSeen, Lone: s.ev.Sources <= 1, Articles: s.ev.Articles,
		Norm: s.norm, SeedID: s.seedID, SeedLang: s.seedLang, TitleID: s.titleID, Sketch: sketch(s.ev.Centroid)}
}

// settle recomputes everything derived from the event's articles, read back
// from the store: lists, title, topic, velocity, rising and score.
func (c *Clusterer) settle(ctx context.Context, s *state, now time.Time) error {
	t, err := c.tally(ctx, s.ev.ID, now)
	if err != nil {
		return fmt.Errorf("cluster: tally event %d: %w", s.ev.ID, err)
	}
	if err := c.pickTitle(ctx, s); err != nil {
		return err
	}
	e := &s.ev
	e.Sources = len(t.sources)
	e.Countries = sortedKeys(t.countries)
	e.Langs = sortedKeys(t.langs)
	e.Places = byCount(t.places)
	if c.protos != nil { // else keep the topic it was saved with
		if c.cprotos == nil {
			c.centreProtos()
		}
		e.Topic = c.topic(t, e.Centroid)
	}
	c.pulse(e, t.arrivals, now)
	return nil
}

// pulse sets the velocity, rising flag and score of an event from its
// arrivals within the window.
func (c *Clusterer) pulse(e *model.Event, arrivals []arrival, now time.Time) {
	hour := now.Add(-time.Hour)
	var lastHour int
	lastSources := map[string]bool{}
	for _, a := range arrivals {
		if a.at.After(hour) {
			lastHour++
			lastSources[a.source] = true
		}
	}
	e.Velocity = float64(lastHour)
	e.Rising = c.rising(e.FirstSeen, arrivals, len(lastSources), now)
	e.Score = Score(e.Sources, len(e.Countries), len(lastSources), now.Sub(e.LastSeen), c.opts.HalfLife)
}

// Refresh recomputes the score and rising flag of every indexed event, as
// both decay with time, saves those that changed and returns them (without
// centroids). Call it every few minutes so stored scores stay current between
// articles. It walks the index a page at a time: only the events seen within
// the last hour have their arrivals read back.
func (c *Clusterer) Refresh(ctx context.Context) ([]model.Event, error) {
	if c.st == nil {
		return nil, errNoState
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []model.Event
	err := c.st.Batch(ctx, func(ctx context.Context) error {
		now := c.opts.Now()
		if err := c.st.PruneIndex(ctx, now.Add(-c.opts.Window), now.Add(-c.opts.LoneWindow)); err != nil {
			return err
		}
		var after int64
		for {
			page, err := c.st.IndexPage(ctx, after, 1000)
			if err != nil || len(page) == 0 {
				return err
			}
			var moved []model.Event
			for _, x := range page {
				after = x.Event.ID
				e := x.Event
				score, rising := e.Score, e.Rising
				var arrivals []arrival
				if now.Sub(e.LastSeen) < time.Hour+time.Minute { // else none in the last hour
					t, err := c.tally(ctx, e.ID, now)
					if err != nil {
						return err
					}
					arrivals = t.arrivals
				}
				c.pulse(&e, arrivals, now)
				if e.Rising == rising && math.Abs(e.Score-score) <= 0.05*score {
					continue
				}
				moved = append(moved, e)
			}
			if err := c.st.UpdateScores(ctx, moved); err != nil {
				return fmt.Errorf("cluster: save scores: %w", err)
			}
			out = append(out, moved...)
		}
	})
	return out, err
}

// candidates returns the events an article may join: those the index scan
// found, read from the store unless the batch already has them, and the
// events the batch touched.
func (c *Clusterer) candidates(ctx context.Context, b *batch, q *query, v []float32) ([]*state, error) {
	var out []*state
	var missing []int64
	for _, f := range q.found {
		if s := b.touched[f.id]; s != nil {
			continue // below, with the touched ones
		} else if s := b.near[f.id]; s != nil {
			out = append(out, s)
		} else {
			missing = append(missing, f.id)
		}
	}
	if len(missing) > 0 {
		xs, err := c.st.Indexed(ctx, missing)
		if err != nil {
			return nil, fmt.Errorf("cluster: read candidates: %w", err)
		}
		for _, x := range xs {
			// Only an event that reaches the bar is kept for the batch's
			// other articles; the others are read again if needed.
			if dot(v, x.Event.Centroid) >= c.opts.Threshold-dotSlack {
				s := fromIndex(x)
				b.near[s.ev.ID] = s
				out = append(out, s)
			}
		}
	}
	for _, s := range b.touched {
		if s.indexed {
			out = append(out, s)
		}
	}
	return out, nil
}

// nearest returns the event most similar to v among its candidates, nil if
// none reaches the threshold. Centroids are normalised, so a dot product is
// the cosine.
func (c *Clusterer) nearest(ctx context.Context, b *batch, q *query, v []float32, lang string, now time.Time) (*state, error) {
	cands, err := c.candidates(ctx, b, q, v)
	if err != nil {
		return nil, err
	}
	var best *state
	bestSim := c.opts.Threshold
	for _, s := range cands {
		if now.Sub(s.ev.LastSeen) >= c.opts.Window {
			continue
		}
		// The fast dot product sums in another order, so it may differ from
		// dot by at most dotSlack: only a row it puts within that slack of
		// the bar is computed again exactly.
		if fastDot(v, s.ev.Centroid) < bestSim-dotSlack {
			continue
		}
		sim := dot(v, s.ev.Centroid)
		if sim < bestSim {
			continue
		}
		// The centroid of many loosely related articles drifts towards a
		// generic vector close to everything in a language; the seed does
		// not, so an article must also stay close to it.
		// Multilingual models score two headlines of one language higher
		// than their meaning alone would: unrelated local news of one
		// language would gather. Within a language the bar is higher.
		bar := c.opts.Threshold - c.opts.SeedSlack
		if lang != "" && lang == s.seedLang {
			bar = c.opts.Threshold + c.opts.SameLangBar
		}
		seed, err := c.seedOf(ctx, s)
		if err != nil {
			return nil, err
		}
		if dot(v, seed) < bar {
			continue
		}
		if err := c.loadMembers(ctx, s); err != nil {
			return nil, err
		}
		if !c.vouched(s, v, lang) {
			continue
		}
		if best == nil || sim > bestSim || s.ev.ID < best.ev.ID {
			best, bestSim = s, sim
		}
	}
	return best, nil
}

// seedOf returns the event's seed vector, read from the store the first time;
// the centroid stands for an unknown seed.
func (c *Clusterer) seedOf(ctx context.Context, s *state) ([]float32, error) {
	if s.seed != nil {
		return s.seed, nil
	}
	if s.seedID != 0 {
		vs, err := c.st.Vectors(ctx, []int64{s.seedID})
		if err != nil {
			return nil, fmt.Errorf("cluster: read seed: %w", err)
		}
		if m := vs[s.seedID]; len(m.Vec) == len(s.ev.Centroid) {
			s.seed = m.Vec
			return m.Vec, nil
		}
	}
	s.seed = slices.Clone(s.ev.Centroid)
	return s.seed, nil
}

// loadMembers reads the event's first members' vectors, once per batch.
func (c *Clusterer) loadMembers(ctx context.Context, s *state) error {
	if s.loaded {
		return nil
	}
	ms, err := c.st.Members(ctx, s.ev.ID, maxMembers)
	if err != nil {
		return fmt.Errorf("cluster: read members: %w", err)
	}
	s.members = s.members[:0]
	for _, m := range ms {
		s.members = append(s.members, member{vec: m.Vec, lang: m.Lang})
	}
	s.loaded = true
	return nil
}

// vouched tells whether a newcomer agrees with at least half of an event's
// first members (two at least), each by the same bar as the seed's. A
// centroid and a seed can both be close to a text the model barely tells
// apart while the members are unrelated to each other: such an event
// gathered "Δύσκολα", a Ukrainian city's Christmas trees and Bosnian
// politics. A story's members agree with each other, so its event keeps
// growing; an incoherent one stops.
func (c *Clusterer) vouched(s *state, v []float32, lang string) bool {
	if len(s.members) < 2 {
		return true
	}
	need, n := max(2, len(s.members)/2), 0
	for _, m := range s.members {
		bar := c.opts.Threshold - c.opts.SeedSlack
		if lang != "" && lang == m.lang {
			bar = c.opts.Threshold + c.opts.SameLangBar
		}
		if dot(v, m.vec) >= bar {
			if n++; n == need {
				return true
			}
		}
	}
	return false
}

// seedSlack is how much less similar to an event's seed than to its centroid
// an article may be.
const seedSlack = 0.05

// sameLangBar is how much more similar to an event's seed an article of the
// seed's own language must be than the threshold.
const sameLangBar = 0.1

// join adds an article and its vector to the event: its centroid, counts,
// times, members and headline candidates.
func (s *state) join(a model.Article, v []float32, now time.Time) {
	if len(s.ev.Centroid) != len(v) { // first article, or a model change
		s.ev.Centroid, s.norm = make([]float32, len(v)), 0
		s.seed, s.seedID, s.seedLang = v, a.ID, strings.ToLower(a.Lang)
	}
	sum := make([]float64, len(v))
	for i, x := range s.ev.Centroid {
		sum[i] = float64(x)*s.norm + float64(v[i])
	}
	var n float64
	for _, x := range sum {
		n += x * x
	}
	s.norm = math.Sqrt(n)
	cen := make([]float32, len(sum))
	for i, x := range sum {
		cen[i] = float32(x)
	}
	s.ev.Centroid = embed.Normalize(cen)
	s.ev.Articles++
	at := articleTime(a, now)
	if s.ev.FirstSeen.IsZero() || at.Before(s.ev.FirstSeen) {
		s.ev.FirstSeen = at
	}
	if at.After(s.ev.LastSeen) {
		s.ev.LastSeen = at
	}
	if len(s.members) < maxMembers {
		s.members = append(s.members, member{vec: v, lang: strings.ToLower(a.Lang)})
	}
	if t := strings.TrimSpace(a.Title); t != "" {
		s.heads = append(s.heads, candidate{id: a.ID, title: t, lang: strings.ToLower(a.Lang), vec: v})
	}
}

// rising: at least RisingSources distinct outlets in the last hour, and either
// the event is younger than two hours or that is RisingFactor times its
// average of distinct outlets per hour before.
func (c *Clusterer) rising(firstSeen time.Time, arrivals []arrival, lastSources int, now time.Time) bool {
	if lastSources < c.opts.RisingSources {
		return false
	}
	start := firstSeen
	if w := now.Add(-c.opts.Window); start.Before(w) {
		start = w
	}
	before := now.Add(-time.Hour).Sub(start).Hours()
	if before < 1 {
		return true // new and already widely covered
	}
	perHour := map[int64]map[string]bool{} // hour bucket -> outlets
	cut := now.Add(-time.Hour)
	for _, a := range arrivals {
		if a.at.After(cut) {
			continue
		}
		b := int64(cut.Sub(a.at) / time.Hour)
		if perHour[b] == nil {
			perHour[b] = map[string]bool{}
		}
		perHour[b][a.source] = true
	}
	var total int
	for _, m := range perHour {
		total += len(m)
	}
	return float64(lastSources) >= c.opts.RisingFactor*float64(total)/before
}

// pickTitle keeps the most central headline among the current title and the
// headlines that joined in this batch; English or French wins when within
// 0.03 of the best. A headline whose vector is unknown (an event indexed
// from its centroid) counts as threshold-similar, so a clearly more central
// new one replaces it.
func (c *Clusterer) pickTitle(ctx context.Context, s *state) error {
	cands := s.heads
	if s.ev.Title != "" && !slices.ContainsFunc(cands, func(h candidate) bool { return h.id == s.titleID && h.id != 0 }) {
		cur := candidate{id: s.titleID, title: s.ev.Title}
		if s.titleID != 0 {
			vs, err := c.st.Vectors(ctx, []int64{s.titleID})
			if err != nil {
				return fmt.Errorf("cluster: read title: %w", err)
			}
			if m, ok := vs[s.titleID]; ok {
				cur.vec, cur.lang = m.Vec, m.Lang
			}
		}
		cands = append([]candidate{cur}, cands...)
	}
	if len(cands) == 0 {
		return nil
	}
	score := func(h candidate) float64 {
		sim := c.opts.Threshold
		if h.vec != nil {
			sim = dot(h.vec, s.ev.Centroid)
		}
		if h.lang == "en" || h.lang == "fr" {
			sim += 0.03
		}
		return sim
	}
	best := 0
	for i := 1; i < len(cands); i++ {
		if score(cands[i]) > score(cands[best]) {
			best = i
		}
	}
	s.ev.Title, s.titleID = cands[best].title, cands[best].id
	s.heads = nil
	return nil
}

// snapshot is the event as returned to callers: its own copies of the lists.
func (s *state) snapshot() model.Event {
	e := s.ev
	e.Countries = slices.Clone(e.Countries)
	e.Langs = slices.Clone(e.Langs)
	e.Places = slices.Clone(e.Places)
	e.Centroid = slices.Clone(e.Centroid)
	return e
}

// Score is an event's importance:
//
//	log1p(sources) × (1 + 0.5·log1p(countries)) × (1 + 0.25·log1p(sourcesLastHour)) × 0.5^(age/halfLife)
//
// where sources and countries are distinct outlets and outlet countries, and
// age is the time since the event was last seen. Breadth of coverage counts
// the most, international reach next, a recent burst a little; a story fades
// with a half-life when nobody writes about it anymore. Distinct outlets, not
// articles, so one outlet repeating itself weighs nothing.
func Score(sources, countries, sourcesLastHour int, age, halfLife time.Duration) float64 {
	if age < 0 {
		age = 0
	}
	decay := math.Pow(0.5, age.Hours()/halfLife.Hours())
	return math.Log1p(float64(sources)) *
		(1 + 0.5*math.Log1p(float64(countries))) *
		(1 + 0.25*math.Log1p(float64(sourcesLastHour))) * decay
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func byCount(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b string) int {
		if m[a] != m[b] {
			return m[b] - m[a]
		}
		return strings.Compare(a, b)
	})
	return out
}
