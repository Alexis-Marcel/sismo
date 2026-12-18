package source

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// DefaultArxivURL is the root of arXiv's RSS feeds.
const DefaultArxivURL = "https://rss.arxiv.org/rss"

// ArxivCategories are the categories the arXiv source reads.
var ArxivCategories = []string{"cs.AI", "cs.CL", "cs.LG"}

// arxivMax caps the papers one category gives per fetch.
const arxivMax = 1000

// arxivAnnounce is the head of an arXiv RSS description.
var arxivAnnounce = regexp.MustCompile(`^arXiv:\S+\s+Announce Type:\s*(\S+)\s*(?:Abstract:\s*)?`)

// Arxiv reads the daily listings of arXiv's AI categories: new papers and
// cross-lists, not replacements.
type Arxiv struct {
	opts options
	c    *client
	mu   sync.Mutex
}

// NewArxiv returns the arXiv source.
func NewArxiv(opts ...Option) *Arxiv {
	o := buildOptions(DefaultArxivURL, opts)
	return &Arxiv{opts: o, c: newClient(o.client, o.version)}
}

// Name implements model.Source.
func (a *Arxiv) Name() string { return "arxiv" }

// Interval implements model.Source.
func (a *Arxiv) Interval() time.Duration { return 6 * time.Hour }

// Fetch implements model.Source.
func (a *Arxiv) Fetch(ctx context.Context) ([]model.Article, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.opts.now()
	feed := Feed{Name: "arXiv", Country: "US", Lang: "en", Topics: []string{"ai", "science"}}
	seen := map[string]bool{}
	var arts []model.Article
	var errs []error
	for _, cat := range ArxivCategories {
		url := a.opts.baseURL + "/" + cat
		body, err := a.c.get(ctx, url, true)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if body == nil {
			continue // not modified
		}
		items, err := parseFeed(body)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", url, err))
			continue
		}
		kept := items[:0]
		for _, it := range items {
			m := arxivAnnounce.FindStringSubmatch(it.Summary)
			if m != nil && m[1] != "new" && m[1] != "cross" {
				continue
			}
			if m != nil {
				it.Summary = it.Summary[len(m[0]):]
			}
			kept = append(kept, it)
		}
		for _, art := range feedArticles(kept, feed, "arxiv", arxivMax, now) {
			if !seen[art.URL] {
				seen[art.URL] = true
				arts = append(arts, art)
			}
		}
	}
	if len(errs) == len(ArxivCategories) {
		return arts, errors.Join(errs...)
	}
	for _, err := range errs {
		a.opts.log.Warn("arxiv", "err", err)
	}
	return arts, nil
}
