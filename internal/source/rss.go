package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Feed is one RSS or Atom feed to read.
type Feed struct {
	URL     string
	Name    string   // the outlet's name, for people
	Country string   // ISO 3166-1 alpha-2 of the outlet
	Lang    string   // ISO 639-1 of its titles
	Topics  []string // topic hints, from model.Topics
}

const (
	// feedMaxItems caps what one feed gives per fetch (some list years).
	feedMaxItems = 60
	// feedMaxAge drops items older than this: news, not archives.
	feedMaxAge = 72 * time.Hour
)

// RSS reads a list of RSS and Atom feeds, one after the other, with
// conditional GET.
type RSS struct {
	opts  options
	c     *client
	feeds []Feed
	mu    sync.Mutex
}

// NewRSS returns a source reading feeds.
func NewRSS(feeds []Feed, opts ...Option) *RSS {
	o := buildOptions("", opts)
	return &RSS{opts: o, c: newClient(o.client, o.version), feeds: feeds}
}

// Name implements model.Source.
func (s *RSS) Name() string { return "rss" }

// Interval implements model.Source.
func (s *RSS) Interval() time.Duration { return 10 * time.Minute }

// Fetch implements model.Source. A feed that fails is logged and skipped; it
// fails only when every feed fails.
func (s *RSS) Fetch(ctx context.Context) ([]model.Article, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var arts []model.Article
	var errs []error
	for _, f := range s.feeds {
		if ctx.Err() != nil {
			return arts, ctx.Err()
		}
		a, err := s.fetchFeed(ctx, f)
		if err != nil {
			errs = append(errs, err)
			s.opts.log.Warn("rss feed", "feed", f.Name, "err", err)
			continue
		}
		arts = append(arts, a...)
	}
	if len(errs) > 0 && len(errs) == len(s.feeds) {
		return arts, errors.Join(errs...)
	}
	return arts, nil
}

func (s *RSS) fetchFeed(ctx context.Context, f Feed) ([]model.Article, error) {
	body, err := s.c.get(ctx, f.URL, true)
	if err != nil || body == nil { // nil body: not modified
		return nil, err
	}
	items, err := parseFeed(body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.URL, err)
	}
	return feedArticles(items, f, "rss", feedMaxItems, s.opts.now()), nil
}

// feedArticles turns feed items into articles: the first max ones of the
// last feedMaxAge.
func feedArticles(items []feedItem, f Feed, origin string, max int, now time.Time) []model.Article {
	var arts []model.Article
	for _, it := range items {
		if len(arts) == max {
			break
		}
		url := Canonical(it.Link)
		if it.Title == "" || !strings.HasPrefix(url, "http") || len(url) > maxURL {
			continue
		}
		pub := it.Published
		if pub.IsZero() || pub.After(now) {
			pub = now
		}
		if now.Sub(pub) > feedMaxAge {
			continue
		}
		dom := domain(url)
		country := f.Country
		if country == "" {
			country = outletCountry(dom)
		}
		arts = append(arts, model.Article{
			URL:       url,
			Title:     cleanTitle(stripOutlet(it.Title, dom)),
			Summary:   truncate(it.Summary, summaryLen),
			Source:    dom,
			Country:   country,
			Lang:      f.Lang,
			Origin:    origin,
			Topics:    append([]string(nil), f.Topics...),
			Published: pub,
			Fetched:   now,
		})
	}
	return arts
}
