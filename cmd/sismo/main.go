// Command sismo is the world's seismograph: it reads the news of the world,
// groups the articles that tell the same story in any language, scores each
// story and tells who listens when one rises. It serves all of it over MCP.
package main

import (
	"context"
	"crypto/subtle"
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
	"github.com/Alexis-Marcel/sismo/internal/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "dev"

// Config is what the parts are made from: flags and environment.
type Config struct {
	Version     string
	DB          string        // SQLite file
	EmbedURL    string        // OpenAI-compatible base URL; empty: the hash embedder
	EmbedModel  string        // e.g. bge-m3
	EmbedKey    string        // API key, may be empty
	EmbedPrefix string        // put before each text embedded (some models want "query: ")
	Sources     []string      // the sources to run; empty: all
	FeedsFile   string        // JSON list of feeds replacing the default ones
	Retention   time.Duration // how long news is kept
	ServeOnly   bool          // serve the database as it is: no source read, no embedder
}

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
	flag.Parse()
	log.SetOutput(os.Stderr)

	cfg, err := configFromEnv(*db)
	if err != nil {
		log.Fatal(err)
	}
	cfg.ServeOnly = *serveOnly
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, *transport, *addr, *once, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, cfg Config, transport, addr string, once bool, stdout io.Writer) error {
	if err := os.MkdirAll(filepath.Dir(cfg.DB), 0o755); err != nil {
		return err
	}
	st, err := openStore(cfg.DB)
	if err != nil {
		return fmt.Errorf("store %s: %w", cfg.DB, err)
	}
	defer st.Close()
	if cfg.ServeOnly {
		if once {
			return errors.New("-once and -serve-only: choose one")
		}
		log.Printf("sismo %s: serving %s as it is, no source read", version, cfg.DB)
		return serve(ctx, transport, addr, mcpserver.New(mcpserver.Options{Store: st, Version: version}), st, cfg.DB)
	}
	if cfg.EmbedURL == "" {
		log.Printf("warning: no SISMO_EMBED_URL, the hash embedder only groups near-identical headlines in one language")
	}
	emb := newEmbedder(cfg)
	srcs, err := pickSources(newSources(cfg), cfg.Sources)
	if err != nil {
		return err
	}
	cl := newClusterer(st, emb)
	if err := cl.Load(ctx); err != nil {
		return fmt.Errorf("load events: %w", err)
	}

	var eng *engine.Engine
	srv := mcpserver.New(mcpserver.Options{Store: st, Status: func() engine.Status { return eng.Status() }, Version: version})
	eng = engine.New(engine.Options{Sources: srcs, Store: st, Clusterer: cl, OnRisen: srv.Risen, Retention: cfg.Retention})
	names := make([]string, len(srcs))
	for i, s := range srcs {
		names[i] = s.Name()
	}
	log.Printf("sismo %s: sources %s, embedder %s, db %s, retention %s", version, strings.Join(names, ","), emb.Name(), cfg.DB, cfg.Retention)

	if once {
		eng.Once(ctx)
		evs, err := st.Events(ctx, model.EventQuery{Since: time.Now().Add(-24 * time.Hour), Limit: 20})
		if err != nil {
			return err
		}
		printTop(stdout, evs)
		return nil
	}

	ctx, cancel := context.WithCancel(ctx)
	ran := make(chan struct{})
	go func() { eng.Run(ctx); close(ran) }()
	defer func() { cancel(); <-ran }() // the engine stops before the store closes
	return serve(ctx, transport, addr, srv, st, cfg.DB)
}

// serve runs the MCP server on the transport until ctx ends.
func serve(ctx context.Context, transport, addr string, srv *mcpserver.Server, st model.Store, db string) error {
	switch transport {
	case "stdio":
		if err := srv.MCP().Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
			return err
		}
		return nil
	case "http":
		token, err := secret("MCP_TOKEN")
		if err != nil {
			return err
		}
		if token == "" {
			log.Printf("warning: no MCP_TOKEN, anyone who reaches %s can use sismo", addr)
		}
		act, err := web.OpenActivity(db)
		if err != nil {
			return err
		}
		defer act.Close()
		ui := web.Handler(web.Options{Store: st, Activity: act, Token: token})
		log.Printf("sismo on http %s/mcp, its page on %s/", addr, addr)
		return serveHTTP(ctx, addr, token, srv.MCP(), ui)
	default:
		return fmt.Errorf("unknown transport %q: stdio or http", transport)
	}
}

// configFromEnv reads the configuration from the environment.
func configFromEnv(db string) (Config, error) {
	cfg := Config{
		Version: version, DB: db,
		EmbedURL: os.Getenv("SISMO_EMBED_URL"), EmbedModel: os.Getenv("SISMO_EMBED_MODEL"),
		EmbedPrefix: os.Getenv("SISMO_EMBED_PREFIX"), FeedsFile: os.Getenv("SISMO_FEEDS_FILE"),
	}
	key, err := secret("SISMO_EMBED_KEY")
	if err != nil {
		return cfg, err
	}
	cfg.EmbedKey = key
	for s := range strings.SplitSeq(os.Getenv("SISMO_SOURCES"), ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			cfg.Sources = append(cfg.Sources, s)
		}
	}
	cfg.Retention, err = days(env("SISMO_RETENTION", "14d"))
	if err != nil {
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

// days reads a number of days ("14d") or a Go duration ("72h").
func days(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if d, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.ParseFloat(d, 64); err == nil && n > 0 {
			return time.Duration(n * 24 * float64(time.Hour)), nil
		}
	} else if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d, nil
	}
	return 0, fmt.Errorf("%q: give days (14d) or a duration (72h)", s)
}

// secret reads NAME, or the file NAME_FILE names.
func secret(name string) (string, error) {
	if f := os.Getenv(name + "_FILE"); f != "" {
		b, err := os.ReadFile(f)
		return strings.TrimSpace(string(b)), err
	}
	return os.Getenv(name), nil
}

func serveHTTP(ctx context.Context, addr, token string, server *mcp.Server, ui http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: handler(token, server, ui), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}

// handler serves MCP on /mcp, stateless as eriphe's servers are (clients of
// the current protocol hear world://rising over subscriptions/listen), and
// GET /healthz without the token; the page (ui, may be nil) takes the rest.
func handler(token string, server *mcp.Server, ui http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", auth(token, mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	if ui != nil {
		mux.Handle("/", ui)
	}
	return mux
}

// auth requires the bearer token when one is set.
func auth(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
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
