package source

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// DefaultHNURL is the root of the official Hacker News API.
const DefaultHNURL = "https://hacker-news.firebaseio.com/v0"

// hnTop is how many top stories a fetch reads.
const hnTop = 60

// HN reads the Hacker News front page through its official API. Stories
// already read are not fetched again.
type HN struct {
	opts options
	c    *client
	mu   sync.Mutex
	seen map[int64]time.Time
}

// NewHN returns the Hacker News source.
func NewHN(opts ...Option) *HN {
	o := buildOptions(DefaultHNURL, opts)
	return &HN{opts: o, c: newClient(o.client, o.version), seen: map[int64]time.Time{}}
}

// Name implements model.Source.
func (h *HN) Name() string { return "hn" }

// Interval implements model.Source.
func (h *HN) Interval() time.Duration { return 10 * time.Minute }

type hnItem struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Score       int    `json:"score"`
	Descendants int    `json:"descendants"`
	Time        int64  `json:"time"`
	Dead        bool   `json:"dead"`
	Deleted     bool   `json:"deleted"`
}

// Fetch implements model.Source: the top stories not read before.
func (h *HN) Fetch(ctx context.Context) ([]model.Article, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.opts.now()
	body, err := h.c.get(ctx, h.opts.baseURL+"/topstories.json", false)
	if err != nil {
		return nil, err
	}
	var ids []int64
	if err := json.Unmarshal(body, &ids); err != nil {
		return nil, fmt.Errorf("hn: topstories: %w", err)
	}
	if len(ids) > hnTop {
		ids = ids[:hnTop]
	}
	for id, t := range h.seen {
		if now.Sub(t) > 72*time.Hour {
			delete(h.seen, id)
		}
	}
	var arts []model.Article
	for _, id := range ids {
		if _, ok := h.seen[id]; ok {
			continue
		}
		body, err := h.c.get(ctx, h.opts.baseURL+"/item/"+strconv.FormatInt(id, 10)+".json", false)
		if err != nil {
			if ctx.Err() != nil {
				return arts, ctx.Err()
			}
			h.opts.log.Warn("hn item", "id", id, "err", err)
			continue
		}
		var it hnItem
		if err := json.Unmarshal(body, &it); err != nil {
			continue
		}
		h.seen[id] = now
		it.Title = cleanTitle(it.Title)
		if it.Type != "story" || it.Dead || it.Deleted || it.Title == "" || len(it.URL) > maxURL {
			continue
		}
		url := it.URL
		if url == "" {
			url = "https://news.ycombinator.com/item?id=" + strconv.FormatInt(it.ID, 10)
		}
		pub := time.Unix(it.Time, 0).UTC()
		if it.Time == 0 {
			pub = now
		}
		arts = append(arts, model.Article{
			URL:       Canonical(url),
			Title:     it.Title,
			Summary:   fmt.Sprintf("%d points, %d comments on Hacker News", it.Score, it.Descendants),
			Source:    "news.ycombinator.com",
			Country:   "US",
			Lang:      "en",
			Origin:    "hn",
			Topics:    []string{"tech"},
			Published: pub,
			Fetched:   now,
		})
	}
	return arts, nil
}
