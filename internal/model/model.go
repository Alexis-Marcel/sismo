// Package model holds the types every part of sismo shares: an article read
// from a source, an event (the articles that tell the same story), and the
// interfaces between the parts. It is the contract between packages: change it
// with care.
package model

import (
	"context"
	"time"
)

// Article is one piece read from a source: a news article, a post, a paper.
type Article struct {
	ID        int64
	URL       string // canonical URL, unique in the store
	Title     string
	Summary   string    // a few sentences at most, may be empty
	Source    string    // the outlet, as a domain: "lemonde.fr", "news.ycombinator.com"
	Country   string    // ISO 3166-1 alpha-2 of the outlet ("FR"), "" if unknown
	Lang      string    // ISO 639-1 of the title ("fr"), "" if unknown
	Origin    string    // the source kind that brought it: "rss", "gdelt", "hn", "arxiv"
	Topics    []string  // topic hints from the source (a feed's topic), may be empty
	Places    []string  // ISO 3166-1 alpha-2 codes of the countries it is about, may be empty
	Published time.Time // when the outlet published it (Fetched if unknown)
	Fetched   time.Time
	EventID   int64 // the event it belongs to, 0 until clustered
}

// Event is one story of the world: every article, in any language, that tells it.
type Event struct {
	ID        int64
	Title     string // a representative headline, in its own language
	Topic     string // one of Topics
	FirstSeen time.Time
	LastSeen  time.Time
	Articles  int       // articles in the event
	Sources   int       // distinct outlets
	Countries []string  // distinct outlet countries (ISO alpha-2), sorted
	Langs     []string  // distinct languages, sorted
	Places    []string  // countries the story is about, most cited first
	Score     float64   // importance: how widely and how fast it is covered
	Velocity  float64   // articles per hour over the last hour
	Rising    bool      // its coverage is growing much faster than its baseline
	Centroid  []float32 // mean embedding of its articles, normalised
}

// Topics are the topics an event may have.
var Topics = []string{
	"geopolitics", "politics", "economy", "tech", "ai", "science",
	"climate", "health", "culture", "sport", "other",
}

// Source reads articles from one place of the world.
type Source interface {
	Name() string            // unique, stable: "rss", "gdelt", "hn", "arxiv"
	Interval() time.Duration // how often to fetch
	// Fetch returns what the source published since its last fetch; it may
	// return articles already seen (the store drops duplicates).
	Fetch(ctx context.Context) ([]Article, error)
}

// Embedder turns texts into vectors that are close when their meaning is.
type Embedder interface {
	Name() string // "openai:bge-m3", "hash"
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// EventQuery selects events, the most important first.
type EventQuery struct {
	Since   time.Time // events seen (LastSeen) since then; zero means 24 hours
	Topic   string    // "" for any
	Country string    // outlet country, "" for any
	Place   string    // country the story is about, "" for any
	Rising  bool      // only rising events
	Limit   int       // 0 means 20
}

// Store keeps articles and events. Implementations are safe for concurrent use.
type Store interface {
	// AddArticles stores the articles not seen before (same URL, or same
	// source and same normalised title) and returns them with their ID.
	AddArticles(ctx context.Context, arts []Article) ([]Article, error)
	// SaveEvent inserts the event when its ID is 0 (setting it), else updates it.
	SaveEvent(ctx context.Context, e *Event) error
	// Assign puts an article in an event.
	Assign(ctx context.Context, articleID, eventID int64) error
	// ActiveEvents returns the events seen since then, centroids included.
	ActiveEvents(ctx context.Context, since time.Time) ([]Event, error)
	// Events returns the events the query selects, the highest score first.
	Events(ctx context.Context, q EventQuery) ([]Event, error)
	// Event returns one event and its articles, the earliest first.
	Event(ctx context.Context, id int64) (Event, []Article, error)
	// Search returns the articles whose title or summary match the words, the
	// newest first, published since then.
	Search(ctx context.Context, words string, since time.Time, limit int) ([]Article, error)
	// Prune drops what was last seen before then (news, not the user's notes).
	Prune(ctx context.Context, before time.Time) error
	Close() error
}
