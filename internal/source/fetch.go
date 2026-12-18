package source

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// errNotFound is returned by get when the server answers 404.
var errNotFound = errors.New("not found")

// maxBody caps what one response may weigh.
const maxBody = 64 << 20

// client does the HTTP requests of a source: its User-Agent, one request at a
// time, and the validators of conditional GET per URL.
type client struct {
	http *http.Client
	ua   string

	mu         sync.Mutex // one request at a time
	validators map[string][2]string
}

func newClient(hc *http.Client, version string) *client {
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	if hc.CheckRedirect == nil {
		c := *hc
		c.CheckRedirect = checkRedirect
		hc = &c
	}
	if version == "" {
		version = "dev"
	}
	return &client{http: hc, ua: "sismo/" + version, validators: map[string][2]string{}}
}

// get fetches url and returns its body, decompressed when the server sent
// gzip unasked. With conditional set, it sends the ETag and Last-Modified of
// the previous answer and returns nil, nil on 304.
func (c *client) get(ctx context.Context, url string, conditional bool) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	if conditional {
		if v, ok := c.validators[url]; ok {
			if v[0] != "" {
				req.Header.Set("If-None-Match", v[0])
			}
			if v[1] != "" {
				req.Header.Set("If-Modified-Since", v[1])
			}
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified && conditional:
		return nil, nil
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%s: %w", url, errNotFound)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	br := bufio.NewReader(io.LimitReader(resp.Body, maxBody))
	var r io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", url, err)
		}
		defer gz.Close()
		r = io.LimitReader(gz, maxBody)
	}
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if conditional {
		c.validators[url] = [2]string{resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")}
	}
	return body, nil
}
