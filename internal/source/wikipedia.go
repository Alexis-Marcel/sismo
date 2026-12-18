package source

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// DefaultWikiURL is the API of the English Wikipedia.
const DefaultWikiURL = "https://en.wikipedia.org/w/api.php"

// wikiTopics maps the section headings of Portal:Current events to topic
// hints. A heading missing here (disasters, law and crime) gives no hint.
var wikiTopics = map[string]string{
	"armed conflicts and attacks": "geopolitics",
	"international relations":     "geopolitics",
	"politics and elections":      "politics",
	"business and economy":        "economy",
	"science and technology":      "science",
	"health and environment":      "health",
	"arts and culture":            "culture",
	"sports":                      "sport",
}

// Wiki reads the English Wikipedia's "Portal:Current events" of today and
// yesterday: each news item, written by editors, with the article it cites.
type Wiki struct {
	opts options
	c    *client
}

// NewWiki returns the Wikipedia current events source.
func NewWiki(opts ...Option) *Wiki {
	o := buildOptions(DefaultWikiURL, opts)
	v := o.version
	if v == "" {
		v = "dev"
	}
	// Wikimedia asks automated clients for a User-Agent that says where they come from.
	return &Wiki{opts: o, c: newClient(o.client, v+" (https://github.com/)")}
}

// Name implements model.Source.
func (w *Wiki) Name() string { return "wiki" }

// Interval implements model.Source.
func (w *Wiki) Interval() time.Duration { return 30 * time.Minute }

// Fetch implements model.Source: the items of today's and yesterday's pages.
// A day whose page does not exist yet is skipped.
func (w *Wiki) Fetch(ctx context.Context) ([]model.Article, error) {
	now := w.opts.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var arts []model.Article
	var firstErr error
	for _, day := range []time.Time{today, today.AddDate(0, 0, -1)} {
		page, err := w.page(ctx, day)
		if err != nil {
			if ctx.Err() != nil {
				return arts, ctx.Err()
			}
			w.opts.log.Warn("wiki page", "day", day.Format(time.DateOnly), "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, it := range parseCurrentEvents(page) {
			arts = append(arts, it.article(day, now))
		}
	}
	if len(arts) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return arts, nil
}

// page returns the HTML of the day's page, "" when it does not exist.
func (w *Wiki) page(ctx context.Context, day time.Time) (string, error) {
	title := fmt.Sprintf("Portal:Current_events/%d_%s_%d", day.Year(), day.Month(), day.Day())
	q := url.Values{
		"action":        {"parse"},
		"page":          {title},
		"prop":          {"text"},
		"format":        {"json"},
		"formatversion": {"2"},
	}
	body, err := w.c.get(ctx, w.opts.baseURL+"?"+q.Encode(), false)
	if err != nil {
		return "", err
	}
	var resp struct {
		Parse struct {
			Text string `json:"text"`
		} `json:"parse"`
		Error *struct {
			Code string `json:"code"`
			Info string `json:"info"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("wiki: %s: %w", title, err)
	}
	if resp.Error != nil {
		if resp.Error.Code == "missingtitle" {
			return "", nil
		}
		return "", fmt.Errorf("wiki: %s: %s", title, resp.Error.Code)
	}
	return resp.Parse.Text, nil
}

// wikiItem is one news item of a day's page.
type wikiItem struct {
	title string
	url   string
	topic string
}

func (it wikiItem) article(day, now time.Time) model.Article {
	dom := domain(it.url)
	var topics []string
	if it.topic != "" {
		topics = []string{it.topic}
	}
	return model.Article{
		URL:       Canonical(it.url),
		Title:     it.title,
		Source:    dom,
		Country:   outletCountry(dom),
		Lang:      "en",
		Origin:    "wiki",
		Topics:    topics,
		Published: seenAt(day, now),
		Fetched:   now,
	}
}

var (
	wikiHeadingRe = regexp.MustCompile(`(?s)<p>\s*<b>(.*?)</b>`)
	wikiAnchorRe  = regexp.MustCompile(`(?s)<a\s[^>]*>`)
	wikiHrefRe    = regexp.MustCompile(`\shref="([^"]*)"`)
)

// parseCurrentEvents returns the news items of a day's page: the innermost
// list items that cite an external article, under their section heading.
func parseCurrentEvents(page string) []wikiItem {
	start := strings.Index(page, `class="current-events-content`)
	if start < 0 {
		return nil
	}
	page = page[start:]
	if end := strings.Index(page, `class="current-events-nav"`); end >= 0 {
		page = page[:end]
	}
	heads := wikiHeadingRe.FindAllStringSubmatchIndex(page, -1)
	var items []wikiItem
	for i, h := range heads {
		end := len(page)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		topic := wikiTopics[strings.ToLower(cleanText(page[h[2]:h[3]]))]
		for _, li := range leafItems(page[h[1]:end]) {
			title, link := splitCitation(li)
			title = cleanTitle(cleanText(tagRe.ReplaceAllString(title, "")))
			if title == "" || link == "" || len(link) > maxURL {
				continue
			}
			items = append(items, wikiItem{title: title, url: link, topic: topic})
		}
	}
	return items
}

// leafItems returns the inner HTML of the <li> elements holding no list.
func leafItems(s string) []string {
	var out []string
	for i := 0; ; {
		j := strings.Index(s[i:], "<li")
		if j < 0 {
			return out
		}
		open := i + j
		gt := strings.IndexByte(s[open:], '>')
		if gt < 0 {
			return out
		}
		body := open + gt + 1
		end := strings.Index(s[body:], "</li>")
		if end < 0 {
			return out
		}
		inner := s[body : body+end]
		if !strings.Contains(inner, "<ul") && !strings.Contains(inner, "<ol") && !strings.Contains(inner, "<li") {
			out = append(out, inner)
		}
		i = body
	}
}

// splitCitation splits an item into its text, before its first external
// link, and that link's URL ("" when it cites none).
func splitCitation(li string) (text, link string) {
	for _, loc := range wikiAnchorRe.FindAllStringIndex(li, -1) {
		tag := li[loc[0]:loc[1]]
		if !strings.Contains(tag, "external") {
			continue
		}
		m := wikiHrefRe.FindStringSubmatch(tag)
		if m == nil {
			continue
		}
		u := html.UnescapeString(m[1])
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		p, err := url.Parse(u)
		if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" ||
			strings.HasSuffix(p.Hostname(), "wikipedia.org") {
			continue
		}
		return li[:loc[0]], u
	}
	return li, ""
}

// seenAt dates an item: the page only gives its day, so an item of today's
// page is dated when sismo first sees it (the store keeps the first copy), and
// an item of an older page at the end of its day; never midnight, which would
// make today's news look hours old.
func seenAt(day, now time.Time) time.Time {
	end := day.Add(24*time.Hour - time.Second)
	if now.Before(end) {
		return now
	}
	return end
}
