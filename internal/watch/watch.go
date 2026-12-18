// Package watch is sismo's personal radar. A client registers named watches,
// each a query of words (with optional topic, place and outlet thresholds),
// and hears when a story starts to match one: an event matches a watch when
// its title or one of its articles' titles holds the query's words, its topic
// and place fit, and at least min_sources outlets cover it. Each event is
// told once per watch.
//
// A Watcher keeps the watches and their matches in a Store (SQLite in
// production, Memory in tests). It sees the events the clusterer changes
// through Wrap, a Clusterer decorator, so the engine needs no change.
package watch

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Watch is one named interest.
type Watch struct {
	Name       string
	Query      string
	Topic      string // one of model.Topics, "" for any
	Place      string // ISO alpha-2 of a country the story is about, "" for any
	MinSources int    // distinct outlets the story needs; 3 when zero
	Created    time.Time
	Notified   time.Time // when its subscribers were last told of new matches
	New        []int64   // the events they were told of then
}

// Match is an event that matched a watch, and when.
type Match struct {
	EventID int64
	At      time.Time
}

// Store keeps the watches and their matches.
type Store interface {
	Watches(ctx context.Context) ([]Watch, error)
	// PutWatch inserts or replaces a watch, keeping its matches.
	PutWatch(ctx context.Context, w Watch) error
	// DeleteWatch drops a watch and its matches; false if there was none.
	DeleteWatch(ctx context.Context, name string) (bool, error)
	// AddMatches records the events a watch matched at that time and returns
	// those it had not matched before. When notified and some are new, the
	// watch's Notified becomes at and its New those ids.
	AddMatches(ctx context.Context, name string, ids []int64, at time.Time, notified bool) ([]int64, error)
	// Matches returns a watch's matches since then, the newest first.
	Matches(ctx context.Context, name string, since time.Time) ([]Match, error)
}

const (
	// DefaultMinSources is the outlets a story needs when a watch says none.
	DefaultMinSources = 3
	// Window is how far back a watch's resource looks, and how far back a new
	// watch looks for the stories it already matches.
	Window = 48 * time.Hour
	// MaxWatches caps the watches.
	MaxWatches = 50
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Errors of Add and Remove.
var (
	ErrName  = errors.New("watch: a name is 1 to 40 lowercase letters, digits, - or _")
	ErrQuery = errors.New("watch: the query has no word")
	ErrTopic = errors.New("watch: unknown topic")
	ErrFull  = fmt.Errorf("watch: at most %d watches", MaxWatches)
)

// Watcher matches changed events against the watches.
type Watcher struct {
	events model.Store
	st     Store
	now    func() time.Time

	changing sync.Mutex // one Changed or Add at a time: Changed reads the seen sets unlocked
	mu       sync.Mutex
	watches  map[string]*compiled
	notify   func(name string, ids []int64)
}

type compiled struct {
	Watch
	q    Query
	seen map[int64]bool // matched already
}

// New loads the watches. now is time.Now when nil.
func New(ctx context.Context, events model.Store, st Store, now func() time.Time) (*Watcher, error) {
	if now == nil {
		now = time.Now
	}
	w := &Watcher{events: events, st: st, now: now, watches: map[string]*compiled{}}
	ws, err := st.Watches(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range ws {
		c, err := compile(x)
		if err != nil {
			log.Printf("watch %s: %v", x.Name, err)
			continue
		}
		ms, err := st.Matches(ctx, x.Name, now().Add(-Window))
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			c.seen[m.EventID] = true
		}
		w.watches[x.Name] = c
	}
	return w, nil
}

// OnMatch sets what hears the events that newly match a watch.
func (w *Watcher) OnMatch(fn func(name string, ids []int64)) {
	w.mu.Lock()
	w.notify = fn
	w.mu.Unlock()
}

// Normalize checks a watch and fills its defaults.
func Normalize(x Watch) (Watch, error) {
	x.Name = strings.ToLower(strings.TrimSpace(x.Name))
	x.Query = strings.TrimSpace(x.Query)
	x.Topic = strings.ToLower(strings.TrimSpace(x.Topic))
	x.Place = strings.ToUpper(strings.TrimSpace(x.Place))
	if !nameRe.MatchString(x.Name) {
		return x, ErrName
	}
	if _, ok := ParseQuery(x.Query); !ok {
		return x, ErrQuery
	}
	if x.Topic != "" && !slices.Contains(model.Topics, x.Topic) {
		return x, fmt.Errorf("%w %q: %s", ErrTopic, x.Topic, strings.Join(model.Topics, ", "))
	}
	if x.MinSources <= 0 {
		x.MinSources = DefaultMinSources
	}
	return x, nil
}

func compile(x Watch) (*compiled, error) {
	x, err := Normalize(x)
	if err != nil {
		return nil, err
	}
	q, _ := ParseQuery(x.Query)
	return &compiled{Watch: x, q: q, seen: map[int64]bool{}}, nil
}

// Add creates or replaces a watch and records, without telling anyone, the
// stories of the last 48 hours it already matches, so that its resource is
// useful at once.
func (w *Watcher) Add(ctx context.Context, x Watch) (Watch, error) {
	c, err := compile(x)
	if err != nil {
		return Watch{}, err
	}
	// One at a time with Changed: a story changing while the watch is added
	// is neither missed nor raced on.
	w.changing.Lock()
	defer w.changing.Unlock()
	now := w.now()
	c.Created = now
	w.mu.Lock()
	old, exists := w.watches[c.Name]
	if !exists && len(w.watches) >= MaxWatches {
		w.mu.Unlock()
		return Watch{}, ErrFull
	}
	if exists { // read under the lock: Changed writes them
		c.Created, c.Notified, c.New = old.Created, old.Notified, old.New
	}
	w.mu.Unlock()
	if err := w.st.PutWatch(ctx, c.Watch); err != nil {
		return Watch{}, err
	}
	evs, err := w.candidates(ctx, c.q, now.Add(-Window))
	if err != nil {
		return Watch{}, err
	}
	ids := matching(ctx, w.events, []*compiled{c}, evs)[c.Name]
	if _, err := w.st.AddMatches(ctx, c.Name, ids, now, false); err != nil {
		return Watch{}, err
	}
	ms, err := w.st.Matches(ctx, c.Name, now.Add(-Window))
	if err != nil {
		return Watch{}, err
	}
	for _, m := range ms {
		c.seen[m.EventID] = true
	}
	w.mu.Lock()
	w.watches[c.Name] = c
	w.mu.Unlock()
	return c.Watch, nil
}

// maxCandidates caps the articles a new watch looks at per group of words.
const maxCandidates = 1000

// candidates are the events whose articles published since then hold the
// words of one of the query's groups, as the store's full-text search finds
// them; matching then checks them word for word.
func (w *Watcher) candidates(ctx context.Context, q Query, since time.Time) ([]model.Event, error) {
	seen := map[int64]bool{}
	var out []model.Event
	for _, g := range q.groups {
		arts, err := w.events.Search(ctx, g.text, since, maxCandidates)
		if err != nil {
			return nil, err
		}
		for _, a := range arts {
			if a.EventID == 0 || seen[a.EventID] {
				continue
			}
			seen[a.EventID] = true
			if e, _, err := w.events.Event(ctx, a.EventID); err == nil {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// Remove drops a watch; false if there was none.
func (w *Watcher) Remove(ctx context.Context, name string) (bool, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	ok, err := w.st.DeleteWatch(ctx, name)
	if err != nil {
		return false, err
	}
	w.mu.Lock()
	_, had := w.watches[name]
	delete(w.watches, name)
	w.mu.Unlock()
	return ok || had, nil
}

// List returns the watches, by name.
func (w *Watcher) List() []Watch {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Watch, 0, len(w.watches))
	for _, c := range w.watches {
		out = append(out, c.Watch)
	}
	slices.SortFunc(out, func(a, b Watch) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Get returns one watch.
func (w *Watcher) Get(name string) (Watch, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.watches[strings.ToLower(name)]
	if !ok {
		return Watch{}, false
	}
	return c.Watch, true
}

// Matches returns a watch's matches of the last 48 hours, the newest first.
func (w *Watcher) Matches(ctx context.Context, name string) ([]Match, error) {
	return w.st.Matches(ctx, name, w.now().Add(-Window))
}

// Changed checks events that just changed against the watches, records the
// new matches and tells OnMatch, once per event per watch.
func (w *Watcher) Changed(ctx context.Context, events []model.Event) error {
	w.changing.Lock()
	defer w.changing.Unlock()
	w.mu.Lock()
	var cs []*compiled
	for _, c := range w.watches {
		cs = append(cs, c)
	}
	notify := w.notify
	w.mu.Unlock()
	if len(cs) == 0 || len(events) == 0 {
		return nil
	}
	now := w.now()
	var errs []error
	for name, ids := range matching(ctx, w.events, cs, events) {
		added, err := w.st.AddMatches(ctx, name, ids, now, true)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		w.mu.Lock()
		c := w.watches[name]
		if c != nil {
			for _, id := range ids {
				c.seen[id] = true
			}
			if len(added) > 0 {
				c.Notified, c.New = now, added
			}
		}
		w.mu.Unlock()
		if len(added) > 0 && c != nil && notify != nil {
			notify(name, added)
		}
	}
	return errors.Join(errs...)
}

// matching returns, by watch name, the events that match and are not seen
// yet. An event's articles are read at most once, and only when its title
// matches no watch it could match.
func matching(ctx context.Context, st model.Store, cs []*compiled, events []model.Event) map[string][]int64 {
	out := map[string][]int64{}
	for _, e := range events {
		if e.ID == 0 {
			continue
		}
		var titles []string
		loaded := false
		for _, c := range cs {
			if c.seen[e.ID] || !c.fits(e) {
				continue
			}
			ok := c.q.Match(e.Title)
			if !ok {
				if !loaded {
					loaded = true
					if _, arts, err := st.Event(ctx, e.ID); err == nil {
						for _, a := range arts {
							titles = append(titles, a.Title)
						}
					}
				}
				ok = slices.ContainsFunc(titles, c.q.Match)
			}
			if ok {
				out[c.Name] = append(out[c.Name], e.ID)
			}
		}
	}
	return out
}

// fits: the event's topic, place and outlets are what the watch asks.
func (c *compiled) fits(e model.Event) bool {
	return e.Sources >= c.MinSources &&
		(c.Topic == "" || e.Topic == c.Topic) &&
		(c.Place == "" || slices.Contains(e.Places, c.Place))
}
