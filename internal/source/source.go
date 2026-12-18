package source

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Option configures a source.
type Option func(*options)

type options struct {
	client  *http.Client
	baseURL string
	version string
	log     *slog.Logger
	now     func() time.Time
}

// WithHTTPClient makes the source use hc for its requests.
func WithHTTPClient(hc *http.Client) Option { return func(o *options) { o.client = hc } }

// WithBaseURL points the source at another server (a test server): the GDELT
// directory, the Hacker News API root or the arXiv RSS root. RSS feeds carry
// their own URLs.
func WithBaseURL(u string) Option { return func(o *options) { o.baseURL = u } }

// WithVersion sets the version sent in the User-Agent "sismo/<version>".
func WithVersion(v string) Option { return func(o *options) { o.version = v } }

// WithLogger makes the source log the feeds it could not read.
func WithLogger(l *slog.Logger) Option { return func(o *options) { o.log = l } }

// withClock replaces time.Now, for tests.
func withClock(now func() time.Time) Option { return func(o *options) { o.now = now } }

func buildOptions(defaultBase string, opts []Option) options {
	o := options{baseURL: defaultBase, log: slog.Default(), now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// Defaults returns every source, ready to use: GDELT, the default RSS feeds,
// Hacker News, arXiv and Wikipedia's current events.
func Defaults(version string) []model.Source {
	v := WithVersion(version)
	return []model.Source{
		NewGDELT(v),
		NewRSS(DefaultFeeds(), v),
		NewHN(v),
		NewArxiv(v),
		NewWiki(v),
	}
}
