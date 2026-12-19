// Command sismo is the world's seismograph: it reads the news of the world,
// groups the articles that tell the same story in any language, scores each
// story and tells who listens when one rises. It serves all of it over MCP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/engine"
	"github.com/Alexis-Marcel/sismo/internal/mcpserver"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/news"
	"github.com/Alexis-Marcel/sismo/internal/story"
	"github.com/Alexis-Marcel/sismo/internal/wake"
	"github.com/Alexis-Marcel/sismo/internal/watch"
	"github.com/Alexis-Marcel/sismo/internal/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "dev"

// Config is what sismo runs with: flags and environment.
type Config struct {
	Version       string
	DB            string        // SQLite file
	Transport     string        // "stdio" or "http"
	Addr          string        // listen address for http
	Token         string        // bearer token for http; empty: open to all who reach it
	Once          bool          // fetch every source once, print the top stories and exit
	ServeOnly     bool          // serve the database as it is: no source read, no embedder
	EmbedURL      string        // OpenAI-compatible base URL; empty: no model, stories not grouped
	EmbedModel    string        // e.g. bge-m3
	EmbedKey      string        // API key, may be empty
	EmbedPrefix   string        // put before each text embedded (some models want "query: ")
	EmbedParallel int           // embedding requests in flight at once; 0: the embedder's default
	Sources       []string      // the sources to run; empty: all
	FeedsFile     string        // JSON list of feeds replacing the default ones
	Retention     time.Duration // how long news is kept
	Public        bool          // the page and GET /api/* open to all, MCP still behind the token
	TrustProxy    bool          // client addresses from CF-Connecting-IP / X-Forwarded-For
	NoRobots      bool          // /robots.txt disallows every crawler

	GDELTBudget       int  // articles one GDELT fetch keeps at most; 0: the source's default
	GDELTWithoutModel bool // run GDELT even without an embedding model
	QueueBatch        int  // articles clustered at a time; 0: the engine's default

	// Waking the embedding machine (internal/wake); none when both
	// WakeMAC and WakeURL are empty.
	WakeMAC       string
	WakeBroadcast string
	WakeURL       string
	WakeToken     string
	WakeQueue     int
	WakeEvery     time.Duration
	WakeAt        []wake.Clock
}

// backlogEvery is how often the queue is drained: every 20 seconds when
// sismo wakes its embedding machine, so a woken PC is put to work before it
// sleeps again; the engine's default otherwise.
func backlogEvery(cfg Config) time.Duration {
	if cfg.wakes() {
		return 20 * time.Second
	}
	return 0
}

// wakes says whether sismo wakes its embedding machine.
func (c Config) wakes() bool { return c.EmbedURL != "" && (c.WakeMAC != "" || c.WakeURL != "") }

// Clusterer groups articles into events; Load reads the active events back
// from the store at start.
type Clusterer interface {
	Load(ctx context.Context) error
	engine.Clusterer
}

func main() {
	transport := flag.String("transport", env("SISMO_TRANSPORT", env("MCP_TRANSPORT", "stdio")), "stdio or http")
	addr := flag.String("addr", env("SISMO_ADDR", env("MCP_ADDR", ":8080")), "listen address for http")
	db := flag.String("db", env("SISMO_DB", "./data/sismo.db"), "SQLite database file")
	once := flag.Bool("once", false, "fetch every source once, print the top stories and exit")
	serveOnly := flag.Bool("serve-only", envBool("SISMO_SERVE_ONLY"), "serve MCP on the database as it is, without reading the sources (snapshots, demos)")
	public := flag.Bool("public", envBool("SISMO_PUBLIC"), "serve the page and its GET /api/* to anyone, read-only and rate-limited; /mcp keeps its token")
	flag.Parse()
	log.SetOutput(os.Stderr)

	cfg, err := configFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	cfg.DB, cfg.Transport, cfg.Addr, cfg.Once, cfg.ServeOnly = *db, *transport, *addr, *once, *serveOnly
	cfg.Public = *public
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run opens the store, then either serves it as it is (ServeOnly), reads the
// sources once and prints the top stories (Once), or runs the engine and
// serves MCP until ctx ends.
func run(ctx context.Context, cfg Config, stdout io.Writer) error {
	if cfg.Once && cfg.ServeOnly {
		return errors.New("-once and -serve-only: choose one")
	}
	if cfg.Public && cfg.Token == "" {
		return errors.New("public mode needs MCP_TOKEN: the page is open to all, /mcp must not be")
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DB), 0o755); err != nil {
		return err
	}
	st, err := openStore(cfg.DB)
	if err != nil {
		return fmt.Errorf("store %s: %w", cfg.DB, err)
	}
	defer st.Close()

	if cfg.ServeOnly {
		log.Printf("sismo %s: serving %s as it is, no source read", cfg.Version, cfg.DB)
		return serve(ctx, cfg, mcpserver.New(mcpserver.Options{Store: st, Version: cfg.Version, Embedder: briefEmbedder(cfg)}), st)
	}
	eng, srv, waker, err := build(ctx, cfg, st)
	if err != nil {
		return err
	}
	linker := newLinker(st)
	if cfg.Once {
		return once(ctx, eng, linker, st, stdout)
	}
	ctx, cancel := context.WithCancel(ctx)
	ran := make(chan struct{})
	go func() { eng.Run(ctx); close(ran) }()
	linked := make(chan struct{})
	go func() {
		if linker != nil {
			linker.Run(ctx)
		}
		close(linked)
	}()
	woke := make(chan struct{})
	go func() {
		if waker != nil {
			waker.Run(ctx)
		}
		close(woke)
	}()
	defer func() { cancel(); <-ran; <-linked; <-woke }() // the engine and the linker stop before the store closes
	return serve(ctx, cfg, srv, st)
}

// newLinker links the events into storylines over weeks, when the store
// keeps them; nil otherwise.
func newLinker(st model.Store) *story.Linker {
	if ss, ok := st.(story.Store); ok {
		return story.NewLinker(story.Options{Store: ss})
	}
	return nil
}

// once reads every source once, links the storylines and prints the top
// stories of the last 24 hours.
func once(ctx context.Context, eng *engine.Engine, linker *story.Linker, st model.Store, stdout io.Writer) error {
	eng.Once(ctx)
	if linker != nil {
		if _, err := linker.Link(ctx); err != nil {
			log.Printf("story: %v", err)
		}
	}
	evs, err := st.Events(ctx, model.EventQuery{Since: time.Now().Add(-24 * time.Hour), Limit: 20})
	if err != nil {
		return err
	}
	printTop(stdout, evs)
	return nil
}

// build makes the engine (sources, embedder, clusterer with its events
// loaded), the MCP server it tells when stories rise, and the waker of the
// embedding machine (nil when none). Without an embedding model nothing is
// grouped, and GDELT is left out unless asked for.
func build(ctx context.Context, cfg Config, st model.Store) (*engine.Engine, *mcpserver.Server, *wake.Waker, error) {
	all, err := newSources(cfg)
	if err != nil {
		return nil, nil, nil, err
	}
	srcs, err := pickSources(all, cfg.Sources)
	if err != nil {
		return nil, nil, nil, err
	}
	var emb model.Embedder
	var cl Clusterer
	embName := "none"
	if cfg.EmbedURL == "" {
		log.Printf("warning: no SISMO_EMBED_URL: articles are stored and searchable, stories are not grouped")
		if !cfg.GDELTWithoutModel {
			if i := slices.IndexFunc(srcs, func(s model.Source) bool { return s.Name() == "gdelt" }); i >= 0 {
				srcs = slices.Delete(srcs, i, i+1)
				log.Printf("gdelt left out: without an embedding model its thousands of articles an hour are of no use (SISMO_GDELT_WITHOUT_MODEL=1 keeps it)")
			}
		}
	} else {
		emb = newEmbedder(cfg)
		embName = emb.Name()
		cl = newClusterer(st, emb, cfg)
		if err := cl.Load(ctx); err != nil {
			return nil, nil, nil, fmt.Errorf("load events: %w", err)
		}
	}
	var eng *engine.Engine
	var waker *wake.Waker
	if cfg.wakes() {
		waker, err = wake.New(wake.Options{MAC: cfg.WakeMAC, Broadcast: cfg.WakeBroadcast, URL: cfg.WakeURL, Token: cfg.WakeToken,
			Queue: cfg.WakeQueue, Every: cfg.WakeEvery, At: cfg.WakeAt,
			State: func() (int, bool) { s := eng.Status(); return s.Backlog, s.Embedder == "unavailable" }})
		if err != nil {
			return nil, nil, nil, err
		}
	} else if cfg.WakeMAC != "" || cfg.WakeURL != "" {
		log.Printf("warning: SISMO_WAKE_* set without SISMO_EMBED_URL: nothing to wake")
	}
	mo := mcpserver.Options{Store: st, Status: func() engine.Status { return eng.Status() }, Version: cfg.Version, Embedder: emb}
	if waker != nil {
		mo.Wake = waker.Last
	}
	srv := mcpserver.New(mo)
	eng = engine.New(engine.Options{Sources: srcs, Store: st, Clusterer: cl, OnRisen: srv.Risen, OnChanged: watchChanged(srv.Watches()), Retention: cfg.Retention,
		StateFile: strings.TrimSuffix(cfg.DB, filepath.Ext(cfg.DB)) + ".state.json", Backlog: cfg.QueueBatch, BacklogEvery: backlogEvery(cfg)})
	names := make([]string, len(srcs))
	for i, s := range srcs {
		names[i] = s.Name()
	}
	log.Printf("sismo %s: sources %s, embedder %s, db %s, retention %s", cfg.Version, strings.Join(names, ","), embName, cfg.DB, cfg.Retention)
	return eng, srv, waker, nil
}

// serve runs the MCP server on the transport until ctx ends; over http, the
// page comes along.
func serve(ctx context.Context, cfg Config, srv *mcpserver.Server, st model.Store) error {
	switch cfg.Transport {
	case "stdio":
		if err := srv.MCP().Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
			return err
		}
		return nil
	case "http":
		if cfg.Token == "" {
			log.Printf("warning: no MCP_TOKEN, anyone who reaches %s can use sismo", cfg.Addr)
		}
		act, _ := st.(web.Activity) // nil when the store cannot count: the strip stays empty
		ui := web.Handler(web.Options{
			Store: st, Activity: act, Token: cfg.Token,
			Public: cfg.Public, TrustProxy: cfg.TrustProxy, NoRobots: cfg.NoRobots, Embedder: briefEmbedder(cfg),
		})
		log.Printf("sismo on http %s/mcp, its page on %s/", cfg.Addr, cfg.Addr)
		return serveHTTP(ctx, cfg.Addr, handler(cfg.Token, srv.MCP(), ui))
	default:
		return fmt.Errorf("unknown transport %q: stdio or http", cfg.Transport)
	}
}

// configFromEnv reads the configuration from the environment.
func configFromEnv() (Config, error) {
	cfg := Config{
		Version:  version,
		EmbedURL: os.Getenv("SISMO_EMBED_URL"), EmbedModel: os.Getenv("SISMO_EMBED_MODEL"),
		EmbedPrefix: os.Getenv("SISMO_EMBED_PREFIX"), EmbedParallel: atoiOr(os.Getenv("SISMO_EMBED_PARALLEL"), 0), FeedsFile: os.Getenv("SISMO_FEEDS_FILE"),
	}
	var err error
	if cfg.EmbedKey, err = secret("SISMO_EMBED_KEY"); err != nil {
		return cfg, err
	}
	if cfg.Token, err = secret("MCP_TOKEN"); err != nil {
		return cfg, err
	}
	for s := range strings.SplitSeq(os.Getenv("SISMO_SOURCES"), ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			cfg.Sources = append(cfg.Sources, s)
		}
	}
	cfg.TrustProxy = envBool("SISMO_TRUST_PROXY")
	cfg.GDELTBudget = atoiOr(os.Getenv("SISMO_GDELT_BUDGET"), 0)
	cfg.GDELTWithoutModel = envBool("SISMO_GDELT_WITHOUT_MODEL")
	cfg.QueueBatch = atoiOr(os.Getenv("SISMO_QUEUE_BATCH"), 0)
	cfg.WakeMAC, cfg.WakeBroadcast, cfg.WakeURL = os.Getenv("SISMO_WAKE_MAC"), os.Getenv("SISMO_WAKE_BROADCAST"), os.Getenv("SISMO_WAKE_URL")
	if cfg.WakeToken, err = secret("SISMO_WAKE_TOKEN"); err != nil {
		return cfg, err
	}
	cfg.WakeQueue = atoiOr(os.Getenv("SISMO_WAKE_QUEUE"), 0)
	if v := os.Getenv("SISMO_WAKE_EVERY"); v != "" {
		if cfg.WakeEvery, err = news.ParseDuration(v); err != nil {
			return cfg, fmt.Errorf("SISMO_WAKE_EVERY: %w", err)
		}
	}
	if cfg.WakeAt, err = wake.ParseTimes(os.Getenv("SISMO_WAKE_AT")); err != nil {
		return cfg, fmt.Errorf("SISMO_WAKE_AT: %w", err)
	}
	cfg.NoRobots = strings.EqualFold(strings.TrimSpace(os.Getenv("SISMO_ROBOTS")), "deny")
	if cfg.Retention, err = news.ParseDuration(env("SISMO_RETENTION", "14d")); err != nil {
		return cfg, fmt.Errorf("SISMO_RETENTION: %w", err)
	}
	return cfg, nil
}

// pickSources keeps the sources named, all when none is.
func pickSources(all []model.Source, names []string) ([]model.Source, error) {
	var known []string
	for _, s := range all {
		known = append(known, s.Name())
	}
	for _, n := range names {
		if !slices.Contains(known, n) {
			return nil, fmt.Errorf("SISMO_SOURCES: no source %q (sources: %s)", n, strings.Join(known, ", "))
		}
	}
	if len(names) == 0 {
		names = known
	}
	var out []model.Source
	for _, s := range all {
		if slices.Contains(names, s.Name()) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no source to run")
	}
	return out, nil
}

// printTop writes the stories as a short table.
func printTop(w io.Writer, evs []model.Event) {
	if len(evs) == 0 {
		fmt.Fprintln(w, "no story yet")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSCORE\tART\tSRC\tCTRY\tTOPIC\tTITLE")
	for _, e := range evs {
		title := short(e.Title, 90)
		if e.Rising {
			title = "↑ " + title
		}
		fmt.Fprintf(tw, "%d\t%.1f\t%d\t%d\t%d\t%s\t%s\n", e.ID, e.Score, e.Articles, e.Sources, len(e.Countries), e.Topic, title)
	}
	tw.Flush()
}

func short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

// secret reads NAME, or the file NAME_FILE names.
func secret(name string) (string, error) {
	if f := os.Getenv(name + "_FILE"); f != "" {
		b, err := os.ReadFile(f)
		return strings.TrimSpace(string(b)), err
	}
	return os.Getenv(name), nil
}

// serveHTTP serves h on addr until ctx ends, then waits (5 seconds at most)
// for the requests in flight, so that the store outlives them.
func serveHTTP(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("http shutdown: %v", err) // long-lived streams: cut them
		srv.Close()
	}
	return nil
}

// handler serves MCP on /mcp, stateless (clients of
// the current protocol hear world://rising over subscriptions/listen), and
// GET /healthz without the token; the page (ui, may be nil) takes the rest.
func handler(token string, server *mcp.Server, ui http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", web.RequireBearer(token, limitBody(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		// Without a token, keep the SDK's guard against a web page reaching a
		// local sismo by DNS rebinding; with one, the token is the guard and
		// clients on the LAN may use any host name.
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: token != ""},
	))))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	if ui != nil {
		mux.Handle("/", ui)
	}
	return mux
}

// maxRequest caps an MCP request body: a tool call is a few hundred bytes.
const maxRequest = 1 << 20

// limitBody refuses request bodies over maxRequest.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxRequest {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
		next.ServeHTTP(w, r)
	})
}

// envBool reads a yes/no variable: 1, true, yes or on mean yes.
func envBool(k string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(k))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// atoiOr reads a positive number, or gives def.
func atoiOr(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 {
		return n
	}
	return def
}

// watchChanged shows the events the clusterer changed to the watches; a
// watch's error is logged, it never fails the fetch.
func watchChanged(w *watch.Watcher) func(context.Context, []model.Event) {
	if w == nil {
		return nil
	}
	return func(ctx context.Context, evs []model.Event) {
		if err := w.Changed(ctx, evs); err != nil {
			log.Printf("watch error=%q", err.Error())
		}
	}
}

// briefEmbedder matches the briefings' interests by meaning; nil without an
// embedding server (then by topic and title words), so serving a database
// as it is starts no model.
func briefEmbedder(cfg Config) model.Embedder {
	if cfg.EmbedURL == "" {
		return nil
	}
	return newEmbedder(cfg)
}
