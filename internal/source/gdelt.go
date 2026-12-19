package source

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// DefaultGDELTURL is where GDELT 2.0 publishes its files.
const DefaultGDELTURL = "https://data.gdeltproject.org/gdeltv2"

const (
	gdeltSlot = 15 * time.Minute
	// gdeltWalkBack is how many slots the first fetch tries back from the
	// newest one listed: the newest files often answer 404 for a while.
	gdeltWalkBack = 12
	// gdeltPerFetch caps the files one fetch reads, so a late start catches up
	// over a few fetches.
	gdeltPerFetch = 4
	// gdeltGiveUp is how old a missing file must be before it is skipped.
	gdeltGiveUp = 3 * time.Hour
	// gdeltPlaces caps the countries kept per article.
	gdeltPlaces = 5
)

// DefaultGDELTBudget is how many articles one GDELT fetch keeps at most, of
// the ~5000 a 15-minute slot brings over both streams.
const DefaultGDELTBudget = 2000

// GKG columns (GDELT 2.0 Global Knowledge Graph, tab-separated).
const (
	gkgDate        = 1
	gkgSourceName  = 3
	gkgDocument    = 4
	gkgLocations   = 9
	gkgV2Locations = 10
	gkgTranslation = 25
	gkgExtras      = 26
)

// gdeltFeed is one of GDELT's two GKG streams.
type gdeltFeed struct {
	list   string // the file listing the newest files
	suffix string // after the slot in a file name
	trans  bool   // translated from another language
	last   time.Time
}

// GDELT reads GDELT's Global Knowledge Graph every 15 minutes: the English
// stream and the stream GDELT translates from 65 languages. Titles stay in
// their own language.
type GDELT struct {
	opts  options
	c     *client
	mu    sync.Mutex
	feeds []*gdeltFeed
}

// NewGDELT returns the GDELT source.
func NewGDELT(opts ...Option) *GDELT {
	o := buildOptions(DefaultGDELTURL, opts)
	return &GDELT{
		opts: o,
		c:    newClient(o.client, o.version),
		feeds: []*gdeltFeed{
			{list: "lastupdate.txt", suffix: ".gkg.csv.zip"},
			{list: "lastupdate-translation.txt", suffix: ".translation.gkg.csv.zip", trans: true},
		},
	}
}

// Name implements model.Source.
func (g *GDELT) Name() string { return "gdelt" }

// Interval implements model.Source.
func (g *GDELT) Interval() time.Duration { return gdeltSlot }

// Fetch implements model.Source: it reads the GKG files published since the
// last fetch, both streams, and keeps a sample of them within its budget (see
// WithGDELTBudget), diverse in outlet countries and outlets. It fails only
// when both streams fail.
func (g *GDELT) Fetch(ctx context.Context) ([]model.Article, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var arts []model.Article
	var errs []error
	for _, f := range g.feeds {
		a, err := g.fetchFeed(ctx, f)
		arts = append(arts, a...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	budget := g.opts.budget
	if budget <= 0 {
		budget = DefaultGDELTBudget
	}
	arts = sample(arts, budget)
	if len(errs) == len(g.feeds) {
		return arts, errors.Join(errs...)
	}
	for _, err := range errs {
		g.opts.log.Warn("gdelt", "err", err)
	}
	return arts, nil
}

var slotRe = regexp.MustCompile(`(\d{14})\.(?:translation\.)?gkg\.csv\.zip`)

func (g *GDELT) fetchFeed(ctx context.Context, f *gdeltFeed) ([]model.Article, error) {
	body, err := g.c.get(ctx, g.opts.baseURL+"/"+f.list, false)
	if err != nil {
		return nil, err
	}
	m := slotRe.FindSubmatch(body)
	if m == nil {
		return nil, fmt.Errorf("gdelt: no GKG file in %s", f.list)
	}
	latest, err := time.Parse("20060102150405", string(m[1]))
	if err != nil {
		return nil, fmt.Errorf("gdelt: %s: %w", f.list, err)
	}

	var slots []time.Time
	if f.last.IsZero() {
		// First fetch: the newest file that exists.
		for i := 0; i < gdeltWalkBack; i++ {
			slots = append(slots, latest.Add(-time.Duration(i)*gdeltSlot))
		}
	} else {
		for t := f.last.Add(gdeltSlot); !t.After(latest); t = t.Add(gdeltSlot) {
			slots = append(slots, t)
		}
	}

	first := f.last.IsZero()
	var arts []model.Article
	done := 0
	for _, slot := range slots {
		if done == gdeltPerFetch {
			break
		}
		url := g.opts.baseURL + "/" + slot.Format("20060102150405") + f.suffix
		zipped, err := g.c.get(ctx, url, false)
		if errors.Is(err, errNotFound) {
			if first {
				continue // try an older slot
			}
			if latest.Sub(slot) > gdeltGiveUp {
				f.last = slot // never coming: skip it
				continue
			}
			break // not out yet: retry next time
		}
		if err != nil {
			return arts, err
		}
		a, err := parseGKGZip(zipped, f.trans, g.opts.now())
		if err != nil {
			return arts, fmt.Errorf("gdelt: %s: %w", url, err)
		}
		arts = append(arts, a...)
		f.last = slot
		done++
		if first {
			break // later fetches go forward from here
		}
	}
	return arts, nil
}

// parseGKGZip reads the CSV file inside a GKG zip.
func parseGKGZip(zipped []byte, translated bool, now time.Time) ([]model.Article, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, err
	}
	if len(zr.File) == 0 {
		return nil, errors.New("empty zip")
	}
	f := zr.File[0]
	if f.UncompressedSize64 > uint64(gkgMaxCSV) {
		return nil, fmt.Errorf("%s: %d bytes unzipped, more than %d", f.Name, f.UncompressedSize64, gkgMaxCSV)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	// The header may lie: count what is really inflated.
	return parseGKG(&capReader{r: rc, left: gkgMaxCSV}, translated, now)
}

// gkgMaxCSV caps the unzipped CSV of one GKG file (a real one weighs tens of
// MB): a zip bomb stops there. A variable for tests.
var gkgMaxCSV int64 = 512 << 20

// errTooBig is returned by a capReader past its cap.
var errTooBig = errors.New("content too big")

// capReader reads r and fails once more than left bytes came out of it.
type capReader struct {
	r    io.Reader
	left int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.left < 0 {
		return 0, errTooBig
	}
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return n, errTooBig
	}
	return n, err
}

// parseGKG reads GKG rows and returns one article per row that has a title.
func parseGKG(r io.Reader, translated bool, now time.Time) ([]model.Article, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 32<<20)
	var arts []model.Article
	for sc.Scan() {
		if a, ok := gkgArticle(strings.Split(sc.Text(), "\t"), translated, now); ok {
			arts = append(arts, a)
		}
	}
	return arts, sc.Err()
}

func gkgArticle(cols []string, translated bool, now time.Time) (model.Article, bool) {
	if len(cols) <= gkgExtras {
		return model.Article{}, false
	}
	url := Canonical(cols[gkgDocument])
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return model.Article{}, false
	}
	dom := strings.TrimPrefix(strings.ToLower(cols[gkgSourceName]), "www.")
	if dom == "" {
		dom = domain(url)
	}
	title := between(cols[gkgExtras], "<PAGE_TITLE>", "</PAGE_TITLE>")
	title = cleanTitle(stripOutlet(strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(title), " ")), dom))
	if title == "" || len(url) > maxURL || junkTitle(title, dom) {
		return model.Article{}, false
	}
	published, err := time.Parse("20060102150405", cols[gkgDate])
	if err != nil {
		published = now
	}
	lang := "en"
	if translated {
		lang = ""
		if src := between(cols[gkgTranslation]+";", "srclc:", ";"); src != "" {
			lang = iso1(src)
		}
	}
	locs := cols[gkgV2Locations]
	if locs == "" {
		locs = cols[gkgLocations]
	}
	return model.Article{
		URL:       url,
		Title:     title,
		Source:    dom,
		Country:   outletCountry(dom),
		Lang:      lang,
		Origin:    "gdelt",
		Places:    gkgPlaces(locs),
		Published: published.UTC(),
		Fetched:   now,
	}, true
}

// gkgPlaces returns the ISO codes of the countries a GKG location field
// names, the most cited first.
func gkgPlaces(field string) []string {
	if field == "" {
		return nil
	}
	count := map[string]int{}
	for _, loc := range strings.Split(field, ";") {
		parts := strings.Split(loc, "#")
		if len(parts) < 3 {
			continue
		}
		if iso, ok := fipsToISO[parts[2]]; ok {
			count[iso]++
		}
	}
	places := make([]string, 0, len(count))
	for c := range count {
		places = append(places, c)
	}
	sort.Slice(places, func(i, j int) bool {
		if count[places[i]] != count[places[j]] {
			return count[places[i]] > count[places[j]]
		}
		return places[i] < places[j]
	})
	if len(places) > gdeltPlaces {
		places = places[:gdeltPlaces]
	}
	return places
}

// between returns the text of s between open and the next close, "" if none.
func between(s, open, close string) string {
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	s = s[i+len(open):]
	j := strings.Index(s, close)
	if j < 0 {
		return ""
	}
	return s[:j]
}

// junkTitle tells whether a GKG page title names no story: a page's section
// or the site itself ("Χαμός - ΤΑ ΝΕΑ", "Respublika - Naujienų ir žinių
// portalas", "Ελλάδα"). The model barely tells such texts apart, so they sit
// close to each other and glued unrelated local news of a dozen countries
// into one event with many outlets.
func junkTitle(title, dom string) bool {
	if len(strings.Fields(title)) == 1 && utf8.RuneCountInString(title) < 8 {
		return true // a section, or a CJK title too short to say anything
	}
	label := outletLabel(dom)
	if t := alnum(title); t == label || t == alnum(dom) {
		return true // the site's name
	}
	for _, sep := range titleSeps {
		i := strings.LastIndex(title, sep)
		if i <= 0 {
			continue
		}
		head, tail := strings.TrimSpace(title[:i]), strings.TrimSpace(title[i+len(sep):])
		if len(strings.Fields(tail)) > 5 {
			return false // a headline after the outlet's name
		}
		if alnum(head) == label {
			return true // the site's name and its motto
		}
		// One short word, then the site's name in capitals: a rubric.
		short := len(strings.Fields(head)) == 1 && utf8.RuneCountInString(head) <= 12
		return short && tail != strings.ToLower(tail) && tail == strings.ToUpper(tail)
	}
	return false
}

// sample keeps at most n articles, taken in turns over the outlet countries
// (sorted) and, within each, in turns over its outlets, so the few outlets
// that publish the most do not crowd the others out. Deterministic; the
// articles kept stay in their order.
func sample(arts []model.Article, n int) []model.Article {
	if len(arts) <= n {
		return arts
	}
	type bucket struct {
		doms  []string
		byDom map[string][]int
		next  int
	}
	buckets := map[string]*bucket{}
	var countries []string
	for i, a := range arts {
		b := buckets[a.Country]
		if b == nil {
			b = &bucket{byDom: map[string][]int{}}
			buckets[a.Country] = b
			countries = append(countries, a.Country)
		}
		if _, ok := b.byDom[a.Source]; !ok {
			b.doms = append(b.doms, a.Source)
		}
		b.byDom[a.Source] = append(b.byDom[a.Source], i)
	}
	sort.Strings(countries)
	for _, b := range buckets {
		sort.Strings(b.doms)
	}
	kept := make([]int, 0, n)
	for len(kept) < n {
		took := false
		for _, c := range countries {
			if len(kept) == n {
				break
			}
			b := buckets[c]
			for range b.doms {
				d := b.doms[b.next]
				b.next = (b.next + 1) % len(b.doms)
				if q := b.byDom[d]; len(q) > 0 {
					kept = append(kept, q[0])
					b.byDom[d] = q[1:]
					took = true
					break
				}
			}
		}
		if !took {
			break
		}
	}
	sort.Ints(kept)
	out := make([]model.Article, len(kept))
	for i, k := range kept {
		out[i] = arts[k]
	}
	return out
}
