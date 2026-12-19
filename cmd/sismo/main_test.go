package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/mcpserver"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeSource struct{ name string }

func (s fakeSource) Name() string            { return s.name }
func (s fakeSource) Interval() time.Duration { return time.Hour }
func (s fakeSource) Fetch(context.Context) ([]model.Article, error) {
	return []model.Article{{URL: "https://" + s.name + ".example.org/1", Title: "Summit in Geneva", Country: "FR"}}, nil
}

// fakeStore keeps the events the fake clusterer makes.
type fakeStore struct {
	model.Store
	mu     sync.Mutex
	events []model.Event
	closed bool
}

func (s *fakeStore) AddArticles(_ context.Context, a []model.Article) ([]model.Article, error) {
	return a, nil
}
func (s *fakeStore) Events(context.Context, model.EventQuery) ([]model.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events, nil
}
func (s *fakeStore) SaveEvent(_ context.Context, e *model.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.events {
		if s.events[i].ID == e.ID {
			s.events[i] = *e
		}
	}
	return nil
}
func (s *fakeStore) Event(_ context.Context, id int64) (model.Event, []model.Article, error) {
	return model.Event{ID: id}, nil, nil
}
func (s *fakeStore) Close() error { s.closed = true; return nil }

type fakeClusterer struct{ st *fakeStore }

func (c fakeClusterer) Load(context.Context) error { return nil }
func (c fakeClusterer) Add(_ context.Context, arts []model.Article) (changed, risen []model.Event, err error) {
	c.st.mu.Lock()
	defer c.st.mu.Unlock()
	for _, a := range arts {
		e := model.Event{ID: int64(len(c.st.events) + 1), Title: a.Title, Topic: "geopolitics", Score: 3.5, Articles: 1, Sources: 1, Countries: []string{a.Country}, Rising: true}
		c.st.events = append(c.st.events, e)
		changed = append(changed, e)
	}
	return changed, nil, nil
}

type fakeEmbedder struct{}

func (fakeEmbedder) Name() string { return "fake" }
func (fakeEmbedder) Embed(_ context.Context, t []string) ([][]float32, error) {
	return make([][]float32, len(t)), nil
}

func wireFakes(t *testing.T) *fakeStore {
	st := &fakeStore{}
	saved := []any{openStore, newSources, newEmbedder, newClusterer}
	t.Cleanup(func() {
		openStore = saved[0].(func(string) (model.Store, error))
		newSources = saved[1].(func(Config) ([]model.Source, error))
		newEmbedder = saved[2].(func(Config) model.Embedder)
		newClusterer = saved[3].(func(model.Store, model.Embedder, Config) Clusterer)
	})
	openStore = func(string) (model.Store, error) { return st, nil }
	newSources = func(Config) ([]model.Source, error) { return []model.Source{fakeSource{"rss"}, fakeSource{"hn"}}, nil }
	newEmbedder = func(Config) model.Embedder { return fakeEmbedder{} }
	newClusterer = func(model.Store, model.Embedder, Config) Clusterer { return fakeClusterer{st} }
	return st
}

// -once fetches the sources chosen, prints the top stories and closes the store.
// A first fetch marks nothing rising: every story is only new to us.
func TestOnce(t *testing.T) {
	st := wireFakes(t)
	cfg := Config{DB: filepath.Join(t.TempDir(), "data", "sismo.db"), Transport: "stdio", Once: true, Sources: []string{"hn"}, Retention: time.Hour, EmbedURL: "http://embed.example.org"}
	var out bytes.Buffer
	if err := run(context.Background(), cfg, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  Summit in Geneva") || strings.Contains(out.String(), "↑") || !strings.Contains(out.String(), "SCORE") || strings.Count(out.String(), "\n") != 2 {
		t.Fatalf("output:\n%s", out.String())
	}
	if !st.closed {
		t.Fatal("store left open")
	}
	if _, err := os.Stat(filepath.Dir(cfg.DB)); err != nil {
		t.Fatal(err)
	}
	cfg.Sources = []string{"gdelt"}
	if err := run(context.Background(), cfg, &out); err == nil || !strings.Contains(err.Error(), "rss, hn") {
		t.Fatalf("unknown source: %v", err)
	}
}

func TestConfigFromEnv(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	os.WriteFile(key, []byte("secret\n"), 0o600)
	t.Setenv("SISMO_EMBED_URL", "http://ollama.example.org:11434/v1")
	t.Setenv("SISMO_EMBED_KEY_FILE", key)
	t.Setenv("SISMO_SOURCES", " RSS, gdelt ,")
	t.Setenv("SISMO_RETENTION", "7d")
	t.Setenv("MCP_TOKEN", "tok")
	cfg, err := configFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EmbedKey != "secret" || strings.Join(cfg.Sources, ",") != "rss,gdelt" || cfg.Retention != 7*24*time.Hour || cfg.Token != "tok" {
		t.Fatalf("%+v", cfg)
	}
	t.Setenv("SISMO_RETENTION", "forever")
	if _, err := configFromEnv(); err == nil {
		t.Fatal("bad retention accepted")
	}
}

// serveHTTP returns only once the requests in flight are answered: the store
// closes after it, so it must outlive them.
func TestServeHTTPWaitsForRequests(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	in, release, answered := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(in)
		<-release
		close(answered)
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveHTTP(ctx, addr, h) }()
	go func() {
		for {
			if res, err := http.Get("http://" + addr + "/"); err == nil {
				res.Body.Close()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	<-in
	cancel()
	select {
	case <-done:
		t.Fatal("returned with a request in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-answered:
	default:
		t.Fatal("returned before the handler ended")
	}
}

// Over HTTP, /healthz is open, /mcp wants the token, and a client with it
// uses the tools.
func TestHTTP(t *testing.T) {
	srv := mcpserver.New(mcpserver.Options{Store: &fakeStore{}, Version: "test"})
	ts := httptest.NewServer(handler("s3cret", srv.MCP(), nil))
	defer ts.Close()
	res, err := http.Get(ts.URL + "/healthz")
	if err != nil || res.StatusCode != 200 {
		t.Fatal(res, err)
	}
	res, err = http.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatal(res.StatusCode, err)
	}
	ctx := context.Background()
	heard := make(chan string, 100)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) { heard <- r.Params.URI },
	}).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{"s3cret"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "world_status"})
	if err != nil || r.IsError {
		t.Fatal(r, err)
	}
	if err := cs.Subscribe(ctx, &mcp.SubscribeParams{URI: "world://rising"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		srv.Risen([]model.Event{{ID: 1}})
		select {
		case uri := <-heard:
			if uri != "world://rising" {
				t.Fatal(uri)
			}
			return
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatal("no notification over http")
		}
	}
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// -serve-only serves the database as it is: no source, embedder or clusterer.
func TestServeOnly(t *testing.T) {
	st := wireFakes(t)
	newSources = func(Config) ([]model.Source, error) { t.Error("sources made"); return nil, nil }
	newEmbedder = func(Config) model.Embedder { t.Error("embedder made"); return fakeEmbedder{} }
	newClusterer = func(model.Store, model.Embedder, Config) Clusterer {
		t.Error("clusterer made")
		return fakeClusterer{st}
	}
	cfg := Config{DB: filepath.Join(t.TempDir(), "sismo.db"), Transport: "http", Addr: "127.0.0.1:0", ServeOnly: true}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := run(ctx, cfg, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !st.closed {
		t.Fatal("store left open")
	}
	cfg.Once = true
	if err := run(context.Background(), cfg, io.Discard); err == nil {
		t.Fatal("-once with -serve-only accepted")
	}
	t.Setenv("SISMO_SERVE_ONLY", "yes")
	if !envBool("SISMO_SERVE_ONLY") {
		t.Fatal("SISMO_SERVE_ONLY=yes not read")
	}
}

// An MCP request over maxRequest is refused before the server reads it.
func TestHTTPRequestTooLarge(t *testing.T) {
	srv := mcpserver.New(mcpserver.Options{Store: &fakeStore{}, Version: "test"})
	ts := httptest.NewServer(handler("s3cret", srv.MCP(), nil))
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(strings.Repeat("x", maxRequest+1)))
	req.Header.Set("Authorization", "Bearer s3cret")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", res.StatusCode)
	}
}

// Public mode refuses to start without a token: /mcp must stay private.
func TestPublicNeedsToken(t *testing.T) {
	wireFakes(t)
	cfg := Config{DB: filepath.Join(t.TempDir(), "sismo.db"), Transport: "http", Addr: "127.0.0.1:0", ServeOnly: true, Public: true}
	if err := run(context.Background(), cfg, io.Discard); err == nil || !strings.Contains(err.Error(), "MCP_TOKEN") {
		t.Fatal("public without MCP_TOKEN accepted:", err)
	}
	t.Setenv("SISMO_TRUST_PROXY", "1")
	t.Setenv("SISMO_ROBOTS", "deny")
	c, err := configFromEnv()
	if err != nil || !c.TrustProxy || !c.NoRobots {
		t.Fatal(c, err)
	}
}

// In public mode the page and its API need no token, /mcp still does.
func TestPublicKeepsMCPPrivate(t *testing.T) {
	srv := mcpserver.New(mcpserver.Options{Store: &fakeStore{}, Version: "test"})
	ui := web.Handler(web.Options{Store: &fakeStore{}, Token: "s3cret", Public: true})
	ts := httptest.NewServer(handler("s3cret", srv.MCP(), ui))
	defer ts.Close()
	res, err := http.Get(ts.URL + "/api/events")
	if err != nil || res.StatusCode != 200 {
		t.Fatal(res.StatusCode, err)
	}
	res, err = http.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatal(res.StatusCode, err)
	}
}

// Without an embedding model nothing is grouped and GDELT is left out, unless
// SISMO_GDELT_WITHOUT_MODEL asks for it.
func TestNoModel(t *testing.T) {
	wireFakes(t)
	newSources = func(Config) ([]model.Source, error) {
		return []model.Source{fakeSource{"gdelt"}, fakeSource{"rss"}}, nil
	}
	newClusterer = func(model.Store, model.Embedder, Config) Clusterer {
		t.Fatal("a clusterer without a model")
		return nil
	}
	for _, keep := range []bool{false, true} {
		cfg := Config{DB: filepath.Join(t.TempDir(), "sismo.db"), GDELTWithoutModel: keep}
		eng, _, waker, err := build(context.Background(), cfg, &fakeStore{})
		if err != nil || waker != nil {
			t.Fatal(err, waker)
		}
		eng.Once(context.Background())
		var names []string
		for _, s := range eng.Status().Sources {
			names = append(names, s.Name)
		}
		want := "rss"
		if keep {
			want = "gdelt,rss"
		}
		if strings.Join(names, ",") != want || eng.Status().Embedder != "none" {
			t.Fatalf("keep %t: sources %v, %+v", keep, names, eng.Status())
		}
	}
}

func TestWakeConfig(t *testing.T) {
	tok := filepath.Join(t.TempDir(), "tok")
	os.WriteFile(tok, []byte("s3\n"), 0o600)
	t.Setenv("SISMO_EMBED_URL", "http://192.0.2.10:11434")
	t.Setenv("SISMO_WAKE_MAC", "00:11:22:33:44:55")
	t.Setenv("SISMO_WAKE_URL", "http://hook.example.org/wake")
	t.Setenv("SISMO_WAKE_TOKEN_FILE", tok)
	t.Setenv("SISMO_WAKE_AT", "06:00,18:30")
	t.Setenv("SISMO_WAKE_EVERY", "2h")
	t.Setenv("SISMO_WAKE_QUEUE", "500")
	t.Setenv("SISMO_GDELT_BUDGET", "1000")
	cfg, err := configFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.wakes() || cfg.WakeToken != "s3" || len(cfg.WakeAt) != 2 || cfg.WakeAt[1].String() != "18:30" ||
		cfg.WakeEvery != 2*time.Hour || cfg.WakeQueue != 500 || cfg.GDELTBudget != 1000 {
		t.Fatalf("%+v", cfg)
	}
	wireFakes(t)
	cfg.DB = filepath.Join(t.TempDir(), "sismo.db")
	if _, _, waker, err := build(context.Background(), cfg, &fakeStore{}); err != nil || waker == nil {
		t.Fatalf("waker %v, %v", waker, err)
	}
	t.Setenv("SISMO_WAKE_AT", "noon")
	if _, err := configFromEnv(); err == nil {
		t.Fatal("bad wake time accepted")
	}
}
