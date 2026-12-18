package live

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Status is what a check found about a channel.
type Status struct {
	Live       bool      // streaming right now
	VideoID    string    // the live video, when live
	Title      string    // what it is showing, when live
	Embeddable bool      // the broadcaster allows playing it in an iframe
	Checked    time.Time // zero: never checked
	Err        string    // the last check failed
}

// Options configure a Checker. The zero value checks YouTube itself.
type Options struct {
	Client      *http.Client     // a 15 s client when nil
	Base        string           // "https://www.youtube.com" when empty (tests point it at a fake)
	TTL         time.Duration    // a status is fresh that long; 30 minutes when 0
	Concurrency int              // checks at once; 4 when 0
	Now         func() time.Time // time.Now when nil
}

// Checker finds which channels are live now. It checks a channel at most once
// per TTL and a few at a time, so it stays cheap and polite. It is safe for
// concurrent use.
type Checker struct {
	o   Options
	sem chan struct{}

	mu sync.Mutex
	st map[string]Status // by channel key
}

// NewChecker makes a checker.
func NewChecker(o Options) *Checker {
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if o.Base == "" {
		o.Base = "https://www.youtube.com"
	}
	if o.TTL == 0 {
		o.TTL = 30 * time.Minute
	}
	if o.Concurrency == 0 {
		o.Concurrency = 4
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Checker{o: o, sem: make(chan struct{}, o.Concurrency), st: map[string]Status{}}
}

// Status returns the last status of a channel; Checked is zero if never checked.
func (c *Checker) Status(key string) Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st[key]
}

// Check checks the channels whose status is older than the TTL, a few at a
// time, and returns when all are done or ctx ends (those left keep their old
// status).
func (c *Checker) Check(ctx context.Context, chs []Channel) {
	var wg sync.WaitGroup
	for _, ch := range chs {
		if st := c.Status(ch.Key); !st.Checked.IsZero() && c.o.Now().Sub(st.Checked) < c.o.TTL {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case c.sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-c.sem }()
			st, err := c.check(ctx, ch)
			if err != nil {
				if ctx.Err() != nil {
					return // cancelled: not the channel's fault
				}
				st = c.Status(ch.Key) // keep what was known
				st.Err = err.Error()
			}
			st.Checked = c.o.Now()
			c.mu.Lock()
			c.st[ch.Key] = st
			c.mu.Unlock()
		}()
	}
	wg.Wait()
}

// The page is the size of a YouTube watch page (about 1.5 MB); read no more.
const maxPage = 4 << 20

func (c *Checker) check(ctx context.Context, ch Channel) (Status, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.o.Base+"/channel/"+ch.YouTube+"/live", nil)
	if err != nil {
		return Status{}, err
	}
	// YouTube serves its markers to browsers only, and a consent page in
	// Europe unless consent is already given (to necessary cookies only).
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120 Safari/537.36")
	req.Header.Set("Accept-Language", "en")
	req.Header.Set("Cookie", "CONSENT=YES+1; SOCS=CAI")
	resp, err := c.o.Client.Do(req)
	if err != nil {
		return Status{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{}, fmt.Errorf("%s: HTTP %d", ch.Key, resp.StatusCode)
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return Status{}, err
	}
	return parse(page)
}

var (
	reVideo = regexp.MustCompile(`"videoDetails":\{"videoId":"([\w-]{6,20})"`)
	reTitle = regexp.MustCompile(`<meta name="title" content="([^"]*)"`)
)

// titleLen is the most runes a stream title keeps: third-party text that
// reaches an assistant.
const titleLen = 200

// cleanTitle turns control characters into spaces and cuts the title to
// titleLen runes.
func cleanTitle(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > titleLen {
		s = string(r[:titleLen]) + "…"
	}
	return s
}

// parse reads a channel's /live page. When the channel streams, the page is
// the live video's watch page: its details say isLive (or isLiveNow) and not
// isUpcoming (a stream only scheduled). When it does not, YouTube shows the
// channel's home page or a past or scheduled video.
func parse(page []byte) (Status, error) {
	if !bytes.Contains(page, []byte(`ytInitialData`)) && !bytes.Contains(page, []byte(`ytInitialPlayerResponse`)) {
		return Status{}, errors.New("not a YouTube page (consent wall or block?)")
	}
	var st Status
	m := reVideo.FindSubmatch(page)
	if m == nil {
		return st, nil // the channel's home page: not live
	}
	st.Live = (bytes.Contains(page, []byte(`"isLiveNow":true`)) || bytes.Contains(page, []byte(`"isLive":true`))) &&
		!bytes.Contains(page, []byte(`"isUpcoming":true`))
	if !st.Live {
		return st, nil
	}
	st.VideoID = string(m[1])
	if t := reTitle.FindSubmatch(page); t != nil {
		st.Title = cleanTitle(html.UnescapeString(string(t[1])))
	}
	st.Embeddable = bytes.Contains(page, []byte(`"playableInEmbed":true`))
	return st, nil
}
