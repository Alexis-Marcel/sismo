package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// BatchSize is the number of texts sent in one request.
const BatchSize = 64

// Option configures an HTTP embedder.
type Option func(*HTTP)

// WithPrefix prepends p to every text, for models trained with one (e5 wants
// "query: " or "passage: ").
func WithPrefix(p string) Option { return func(h *HTTP) { h.prefix = p } }

// WithRetries sets how many times a request is retried on 429 or 5xx (3 by
// default) and the first backoff, doubled at each retry (500ms by default).
func WithRetries(n int, backoff time.Duration) Option {
	return func(h *HTTP) { h.retries, h.backoff = n, backoff }
}

// WithParallel sets how many requests may be in flight at once for one Embed
// call (2 by default): a server running on several cores, or behind a queue,
// answers more texts per second when it always has the next batch waiting.
func WithParallel(n int) Option { return func(h *HTTP) { h.parallel = max(n, 1) } }

// HTTP is an embedder behind an OpenAI-compatible /v1/embeddings endpoint.
type HTTP struct {
	url, model, apiKey, prefix string
	client                     *http.Client
	retries                    int
	backoff                    time.Duration
	parallel                   int
}

// NewHTTP returns an embedder that posts to baseURL+"/v1/embeddings". apiKey
// may be empty (Ollama); client may be nil (a client with a 2-minute timeout).
func NewHTTP(baseURL, model, apiKey string, client *http.Client, opts ...Option) model.Embedder {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	base := strings.TrimRight(baseURL, "/")
	base = strings.TrimSuffix(base, "/v1")
	h := &HTTP{url: base + "/v1/embeddings", model: model, apiKey: apiKey,
		client: client, retries: 3, backoff: 500 * time.Millisecond, parallel: 2}
	for _, o := range opts {
		o(h)
	}
	return h
}

// Name implements model.Embedder.
func (h *HTTP) Name() string { return "http:" + h.model }

// Embed implements model.Embedder. It sends the texts in batches of
// BatchSize, up to the parallel setting at once, and stops at the first error.
func (h *HTTP) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	n := (len(texts) + BatchSize - 1) / BatchSize
	if n == 0 {
		return out, nil
	}
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	next := make(chan int)
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for range min(h.parallel, n) {
		wg.Go(func() {
			for start := range next {
				end := min(start+BatchSize, len(texts))
				vs, err := h.batch(ctx, texts[start:end])
				if err != nil {
					errs <- err
					cancel()
					continue
				}
				copy(out[start:end], vs)
			}
		})
	}
feed:
	for start := 0; start < len(texts); start += BatchSize {
		select {
		case next <- start:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil { // the first error: the others follow its cancel
		return nil, err
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type request struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type response struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

func (h *HTTP) batch(ctx context.Context, texts []string) ([][]float32, error) {
	in := make([]string, len(texts))
	for i, t := range texts {
		if t = strings.TrimSpace(t); t == "" {
			t = " " // some servers refuse an empty input
		}
		in[i] = h.prefix + t
	}
	body, err := json.Marshal(request{Model: h.model, Input: in})
	if err != nil {
		return nil, err
	}
	wait := h.backoff
	for attempt := 0; ; attempt++ {
		vs, retryAfter, err := h.post(ctx, body, len(texts))
		if err == nil {
			return vs, nil
		}
		if retryAfter < 0 || attempt >= h.retries {
			return nil, err
		}
		d := max(wait, retryAfter)
		wait *= 2
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(d):
		}
	}
}

// post sends one request. retryAfter is negative when the error is final, else
// the minimum wait the server asked for (0 if none).
func (h *HTTP) post(ctx context.Context, body []byte, n int) (vs [][]float32, retryAfter time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return nil, -1, err
	}
	req.Header.Set("Content-Type", "application/json")
	if h.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+h.apiKey)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, -1, ctx.Err()
		}
		return nil, 0, fmt.Errorf("embed: %w", err) // network errors are retried
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("embed: read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("embed: %s: %s", resp.Status, snippet(data))
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			s, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			return nil, time.Duration(s) * time.Second, err
		}
		return nil, -1, err
	}
	var r response
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, -1, fmt.Errorf("embed: decode: %w", err)
	}
	if len(r.Data) != n {
		return nil, -1, fmt.Errorf("embed: %d vectors for %d texts", len(r.Data), n)
	}
	vs = make([][]float32, n)
	for _, d := range r.Data {
		if d.Index < 0 || d.Index >= n || vs[d.Index] != nil {
			return nil, -1, fmt.Errorf("embed: bad index %d", d.Index)
		}
		vs[d.Index] = Normalize(d.Embedding)
	}
	return vs, 0, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
