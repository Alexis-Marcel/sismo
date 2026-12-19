package cluster

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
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
	Window         time.Duration    // an event not seen for this long leaves memory (48h)
	LoneWindow     time.Duration    // a one-article event not joined for this long leaves memory (6h)
	MaxActive      int              // events kept in memory at most; the least covered leave first (50000)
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
	if o.MaxActive <= 0 {
		o.MaxActive = 50000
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

// Clusterer assigns articles to events. It is safe for concurrent use.
type Clusterer struct {
	st   model.Store
	emb  model.Embedder
	opts Options

	mu      sync.Mutex
	events  map[int64]*state
	protos  map[string][]float32 // topic prototypes, embedded once
	cprotos map[string][]float32 // the prototypes centred like the articles
	affixes affixes              // outlets' title frames, stripped before embedding
	space   space                // the means removed from vectors before comparing them
}

// state is what the clusterer remembers of an active event.
type state struct {
	ev        model.Event
	sum       []float64 // sum of member vectors: centroid before normalising
	seed      []float32 // the first member's vector (the centroid after a reload): keeps the event from drifting
	seedLang  string    // the first member's language, "" after a reload
	sources   map[string]bool
	copies    map[string]string // normalised title -> the first outlet that ran it
	countries map[string]bool
	langs     map[string]bool
	places    map[string]int
	hints     map[string]int // topic hints of the articles
	votes     map[string]int // the topic prototype nearest to each article
	arrivals  []arrival      // within the window, for velocity and rising
	titles    []candidate    // headline candidates
	members   []member       // the first maxMembers articles' vectors, to vouch for newcomers
}

// member is an article's centred vector and language, kept to check that a
// newcomer agrees with more than one article of the event.
type member struct {
	vec  []float32
	lang string
}

// maxMembers bounds the member vectors kept per event.
const maxMembers = 32

type arrival struct {
	at     time.Time
	source string
}

type candidate struct {
	title, lang string
	vec         []float32 // nil for a headline reloaded from the store
}

// New returns a clusterer saving its events in st.
func New(st model.Store, emb model.Embedder, opts Options) *Clusterer {
	opts.defaults(emb)
	return &Clusterer{st: st, emb: emb, opts: opts, events: map[int64]*state{}}
}

// Load reads the active events and their articles from the store, so a
// restart continues the same events.
func (c *Clusterer) Load(ctx context.Context) error {
	now := c.opts.Now()
	evs, err := c.st.ActiveEvents(ctx, now.Add(-c.opts.Window))
	if err != nil {
		return fmt.Errorf("cluster: load: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.opts.MeansPath != "" {
		if err := c.space.load(c.opts.MeansPath); err != nil {
			return fmt.Errorf("cluster: load means: %w", err)
		}
	}
	for _, e := range evs {
		ev, arts, err := c.st.Event(ctx, e.ID)
		if err != nil {
			return fmt.Errorf("cluster: load event %d: %w", e.ID, err)
		}
		if len(ev.Centroid) == 0 {
			ev.Centroid = e.Centroid
		}
		s := newState(ev)
		n := float64(max(ev.Articles, 1))
		for i, x := range ev.Centroid {
			s.sum[i] = float64(x) * n
		}
		s.seed = slices.Clone(ev.Centroid)
		for _, a := range arts {
			c.affixes.observe(a.Source, a.Title) // relearn the outlets' frames
			s.note(a, now, c.opts.Window)
		}
		s.titles = []candidate{{title: ev.Title}}
		c.events[ev.ID] = s
	}
	return nil
}

func newState(ev model.Event) *state {
	return &state{ev: ev, sum: make([]float64, len(ev.Centroid)),
		sources: map[string]bool{}, copies: map[string]string{}, countries: map[string]bool{}, langs: map[string]bool{},
		places: map[string]int{}, hints: map[string]int{}, votes: map[string]int{}}
}

// note records an article's outlet, country, language, places, hints and
// arrival. A syndicated copy (a title another outlet of the same country
// already ran in the event) counts as that outlet: a local chain republishing
// one story is one voice. The same wire headline run in several countries is
// a story travelling, and each outlet counts.
func (s *state) note(a model.Article, now time.Time, window time.Duration) {
	src := a.Source
	if k := letters(a.Title); k != "" {
		k += "\x00" + strings.ToUpper(a.Country)
		if first, ok := s.copies[k]; ok {
			src = first
		} else {
			s.copies[k] = src
		}
	}
	if src != "" {
		s.sources[src] = true
	}
	if a.Country != "" {
		s.countries[strings.ToUpper(a.Country)] = true
	}
	if a.Lang != "" {
		s.langs[strings.ToLower(a.Lang)] = true
	}
	for _, p := range a.Places {
		s.places[strings.ToUpper(p)]++
	}
	for _, h := range a.Topics {
		if slices.Contains(model.Topics, h) {
			s.hints[h]++
		}
	}
	at := articleTime(a, now)
	if now.Sub(at) < window {
		s.arrivals = append(s.arrivals, arrival{at: at, source: src})
	}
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
// assigned in the store.
func (c *Clusterer) Add(ctx context.Context, arts []model.Article) (changed, risen []model.Event, err error) {
	if len(arts) == 0 {
		return nil, nil, nil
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
	order := make([]int, len(arts))
	for i := range order {
		order[i] = i
	}
	now := c.opts.Now()
	sort.SliceStable(order, func(i, j int) bool {
		return articleTime(arts[order[i]], now).Before(articleTime(arts[order[j]], now))
	})

	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire(now)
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
	touched := map[int64]*state{}
	isNew := map[int64]bool{}
	for _, i := range order {
		a, v := arts[i], vecs[i]
		var s *state
		if !generic[i] {
			s = c.nearest(v, strings.ToLower(a.Lang), now)
		}
		if s == nil { // a new event, saved once it has its first article
			s = newState(model.Event{})
			s.join(a, v, now, c.opts.Window)
			c.refresh(s, now)
			if err := c.st.SaveEvent(ctx, &s.ev); err != nil {
				return nil, nil, fmt.Errorf("cluster: save event: %w", err)
			}
			isNew[s.ev.ID] = true
			// A generic article stays alone: what is close to everything
			// would gather anything.
			if !generic[i] && now.Sub(s.ev.LastSeen) < c.opts.Window {
				c.events[s.ev.ID] = s
			}
		} else {
			s.join(a, v, now, c.opts.Window)
		}
		touched[s.ev.ID] = s
		s.votes[c.nearestTopic(v)]++
		if a.ID != 0 {
			if err := c.st.Assign(ctx, a.ID, s.ev.ID); err != nil {
				return nil, nil, fmt.Errorf("cluster: assign: %w", err)
			}
		}
	}
	gone, err := c.mergeTouched(ctx, touched)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range gone {
		changed = append(changed, s.snapshot())
	}
	ids := make([]int64, 0, len(touched))
	for id := range touched {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		s := touched[id]
		was := s.ev.Rising && !isNew[id]
		c.refresh(s, now)
		if err := c.st.SaveEvent(ctx, &s.ev); err != nil {
			return nil, nil, fmt.Errorf("cluster: save event: %w", err)
		}
		changed = append(changed, s.snapshot())
		if s.ev.Rising && !was {
			risen = append(risen, s.snapshot())
		}
	}
	return changed, risen, nil
}

// Refresh recomputes the score and rising flag of every active event, as both
// decay with time, saves those that changed and returns them. Call it every
// few minutes so stored scores stay current between articles.
func (c *Clusterer) Refresh(ctx context.Context) ([]model.Event, error) {
	now := c.opts.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire(now)
	var out []model.Event
	for _, s := range c.events {
		score, rising := s.ev.Score, s.ev.Rising
		c.refresh(s, now)
		if s.ev.Rising == rising && math.Abs(s.ev.Score-score) <= 0.05*score {
			continue
		}
		if err := c.st.SaveEvent(ctx, &s.ev); err != nil {
			return out, fmt.Errorf("cluster: save event: %w", err)
		}
		out = append(out, s.snapshot())
	}
	slices.SortFunc(out, func(a, b model.Event) int { return int(a.ID - b.ID) })
	return out, nil
}

// expire drops the events not seen within the window, the lone ones (one
// article) not joined within LoneWindow, and old arrivals; then, past
// MaxActive, the least covered and oldest events. Memory stays bounded
// whatever the volume: with a weak embedder nearly every article is its own
// event, and a day of GDELT would otherwise keep hundreds of thousands.
func (c *Clusterer) expire(now time.Time) {
	for id, s := range c.events {
		age := now.Sub(s.ev.LastSeen)
		if age >= c.opts.Window || (len(s.sources) <= 1 && age >= c.opts.LoneWindow) {
			delete(c.events, id)
			continue
		}
		k := 0
		for _, a := range s.arrivals {
			if now.Sub(a.at) < c.opts.Window {
				s.arrivals[k] = a
				k++
			}
		}
		s.arrivals = s.arrivals[:k]
	}
	if over := len(c.events) - c.opts.MaxActive; over > 0 {
		ids := make([]int64, 0, len(c.events))
		for id := range c.events {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b int64) int {
			x, y := c.events[a], c.events[b]
			if d := len(x.sources) - len(y.sources); d != 0 {
				return d
			}
			return x.ev.LastSeen.Compare(y.ev.LastSeen)
		})
		for _, id := range ids[:over] {
			delete(c.events, id)
		}
	}
}

// nearest returns the active event most similar to v, nil if none reaches
// the threshold. Centroids are normalised, so a dot product is the cosine.
func (c *Clusterer) nearest(v []float32, lang string, now time.Time) *state {
	var best *state
	bestSim := c.opts.Threshold
	for _, s := range c.events {
		if now.Sub(s.ev.LastSeen) >= c.opts.Window {
			continue
		}
		// The fast dot product sums in another order, so it may differ from
		// dot by at most dotSlack: only a row it puts within that slack of
		// the bar is computed again exactly, which keeps the choice
		// identical to a plain scan.
		if fastDot(v, s.ev.Centroid) < bestSim-dotSlack {
			continue
		}
		if sim := dot(v, s.ev.Centroid); sim >= bestSim {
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
			if s.seed != nil && dot(v, s.seed) < bar {
				continue
			}
			if !c.vouched(s, v, lang) {
				continue
			}
			if best == nil || sim > bestSim || s.ev.ID < best.ev.ID {
				best, bestSim = s, sim
			}
		}
	}
	return best
}

// vouched tells whether a newcomer agrees with at least half of an event's
// kept members (two at least), each by the same bar as the seed's. A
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

// join adds an article and its vector to the event.
func (s *state) join(a model.Article, v []float32, now time.Time, window time.Duration) {
	if len(s.sum) != len(v) { // first article, or a model change
		s.sum = make([]float64, len(v))
		s.seed = v
		s.seedLang = strings.ToLower(a.Lang)
	}
	for i, x := range v {
		s.sum[i] += float64(x)
	}
	cen := make([]float32, len(s.sum))
	for i, x := range s.sum {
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
	s.note(a, now, window)
	if len(s.members) < maxMembers {
		s.members = append(s.members, member{vec: v, lang: strings.ToLower(a.Lang)})
	}
	if t := strings.TrimSpace(a.Title); t != "" {
		s.titles = append(s.titles, candidate{title: t, lang: strings.ToLower(a.Lang), vec: v})
	}
}

// maxTitles bounds the headline candidates kept per event.
const maxTitles = 24

// refresh recomputes everything derived from the members: lists, title,
// topic, velocity, rising and score.
func (c *Clusterer) refresh(s *state, now time.Time) {
	e := &s.ev
	e.Sources = len(s.sources)
	e.Countries = sortedKeys(s.countries)
	e.Langs = sortedKeys(s.langs)
	e.Places = byCount(s.places)
	s.pickTitle(c.opts.Threshold)
	if c.protos != nil { // else keep the topic it was saved with
		if c.cprotos == nil {
			c.centreProtos()
		}
		e.Topic = c.topic(s)
	}

	hour := now.Add(-time.Hour)
	var lastHour int
	lastSources := map[string]bool{}
	for _, a := range s.arrivals {
		if a.at.After(hour) {
			lastHour++
			lastSources[a.source] = true
		}
	}
	e.Velocity = float64(lastHour)
	e.Rising = c.rising(s, len(lastSources), now)
	e.Score = Score(e.Sources, len(e.Countries), len(lastSources), now.Sub(e.LastSeen), c.opts.HalfLife)
}

// rising: at least RisingSources distinct outlets in the last hour, and either
// the event is younger than two hours or that is RisingFactor times its
// average of distinct outlets per hour before.
func (c *Clusterer) rising(s *state, lastSources int, now time.Time) bool {
	if lastSources < c.opts.RisingSources {
		return false
	}
	start := s.ev.FirstSeen
	if w := now.Add(-c.opts.Window); start.Before(w) {
		start = w
	}
	before := now.Add(-time.Hour).Sub(start).Hours()
	if before < 1 {
		return true // new and already widely covered
	}
	perHour := map[int64]map[string]bool{} // hour bucket -> outlets
	cut := now.Add(-time.Hour)
	for _, a := range s.arrivals {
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

// pickTitle keeps the most central headline; English or French wins when
// within 0.03 of the best. A reloaded headline (no vector) counts as
// threshold-similar, so a clearly more central new one replaces it.
func (s *state) pickTitle(threshold float64) {
	if len(s.titles) == 0 {
		return
	}
	score := func(c candidate) float64 {
		sim := threshold
		if c.vec != nil {
			sim = dot(c.vec, s.ev.Centroid)
		}
		if c.lang == "en" || c.lang == "fr" {
			sim += 0.03
		}
		return sim
	}
	slices.SortStableFunc(s.titles, func(a, b candidate) int {
		sa, sb := score(a), score(b)
		switch {
		case sa > sb:
			return -1
		case sa < sb:
			return 1
		}
		return 0
	})
	if len(s.titles) > maxTitles {
		s.titles = s.titles[:maxTitles]
	}
	s.ev.Title = s.titles[0].title
}

func (s *state) snapshot() model.Event {
	e := s.ev
	e.Countries = slices.Clone(e.Countries)
	e.Langs = slices.Clone(e.Langs)
	e.Places = slices.Clone(e.Places)
	e.Centroid = slices.Clone(e.Centroid)
	return e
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
