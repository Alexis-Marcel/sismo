package e2e

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/cluster"
	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/engine"
	"github.com/Alexis-Marcel/sismo/internal/mcpserver"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/source"
	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fixtureSlot is the GDELT slot the fixtures were recorded at: the tests move
// it to the current slot, so the fixtures stay "today".
const fixtureSlot = "20261218104500"

// outlet is a feed of the fake world.
type outlet struct {
	name, country, lang string
}

// The outlets that publish the rising story in phase 2.
var quakeOutlets = []outlet{
	{"outlet1", "US", "en"}, {"outlet2", "GB", "en"}, {"outlet3", "AU", "en"}, {"outlet4", "CA", "en"},
	{"outlet5", "IE", "en"}, {"outlet6", "NZ", "en"}, {"outlet7", "IN", "en"}, {"outlet8", "ZA", "en"},
}

const quakeTitle = "Magnitude 8 earthquake strikes off Chile, tsunami warning issued"

var quakeWords = map[string]string{
	"outlet1": "today", "outlet2": "overnight", "outlet3": "officially", "outlet4": "nationwide",
	"outlet5": "urgently", "outlet6": "again", "outlet7": "locally", "outlet8": "widely",
}

// world is a fake internet: GDELT, a few RSS feeds, Hacker News and arXiv,
// all served from one httptest server. Phase 1 is a calm morning; phase 2
// adds a story that many outlets publish in the last hour; phase 3 only adds one
// more outlet repeating a phase-1 headline.
type world struct {
	t     *testing.T
	srv   *httptest.Server
	now   time.Time
	slot  string
	en    []byte // GKG zips
	trans []byte
	arxiv map[string][]byte

	mu    sync.Mutex
	phase int
}

func newWorld(t testing.TB) *world {
	now := time.Now().UTC()
	w := &world{now: now, slot: now.Add(-time.Minute).Truncate(15 * time.Minute).Format("20060102150405"), phase: 1, arxiv: map[string][]byte{}}
	w.en = gkgZip(t, "gkg-en.csv", w.slot)
	w.trans = gkgZip(t, "gkg-translation.csv", w.slot)
	pub := now.Add(-time.Hour).Format(time.RFC1123Z)
	for _, cat := range []string{"cs.AI", "cs.CL"} {
		b, err := os.ReadFile(filepath.Join("testdata", "arxiv-"+cat+".xml"))
		if err != nil {
			t.Fatal(err)
		}
		w.arxiv[cat] = []byte(strings.ReplaceAll(string(b), "Fri, 18 Dec 2026 00:00:00 -0500", pub))
	}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *world) setPhase(p int) {
	w.mu.Lock()
	w.phase = p
	w.mu.Unlock()
}

func gkgZip(t testing.TB, name, slot string) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create(strings.TrimSuffix(name, ".csv") + ".csv")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, strings.ReplaceAll(string(b), fixtureSlot, slot))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	phase := w.phase
	w.mu.Unlock()
	p := r.URL.Path
	switch {
	case p == "/gdelt/lastupdate.txt":
		fmt.Fprintf(rw, "1 x http://data.example.org/gdeltv2/%s.gkg.csv.zip\n", w.slot)
	case p == "/gdelt/lastupdate-translation.txt":
		fmt.Fprintf(rw, "1 x http://data.example.org/gdeltv2/%s.translation.gkg.csv.zip\n", w.slot)
	case p == "/gdelt/"+w.slot+".gkg.csv.zip":
		rw.Write(w.en)
	case p == "/gdelt/"+w.slot+".translation.gkg.csv.zip":
		rw.Write(w.trans)
	case strings.HasPrefix(p, "/arxiv/"):
		cat := strings.TrimPrefix(p, "/arxiv/")
		if b, ok := w.arxiv[cat]; ok {
			rw.Write(b)
			return
		}
		rw.Write(w.arxiv["cs.AI"]) // cs.LG: the same papers, dropped as duplicates
	case p == "/hn/topstories.json":
		rw.Write([]byte("[901, 902, 903]"))
	case strings.HasPrefix(p, "/hn/item/"):
		w.hnItem(rw, strings.TrimSuffix(strings.TrimPrefix(p, "/hn/item/"), ".json"))
	case strings.HasPrefix(p, "/rss/"):
		w.rss(rw, strings.TrimPrefix(p, "/rss/"), phase)
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) hnItem(rw http.ResponseWriter, id string) {
	titles := map[string]string{
		"901": "Show HN: A tiny SQLite replication tool written in Go",
		"902": "The unreasonable effectiveness of small language models",
		"903": "Ask HN: How do you keep up with world news?",
	}
	title, ok := titles[id]
	if !ok {
		http.NotFound(rw, nil)
		return
	}
	json.NewEncoder(rw).Encode(map[string]any{
		"id": json.Number(id), "type": "story", "title": title, "url": "https://blog.example.org/post-" + id,
		"score": 120, "descendants": 40, "time": w.now.Add(-30 * time.Minute).Unix(),
	})
}

type item struct{ title, summary, link string }

// rss serves one feed's items for the phase.
func (w *world) rss(rw http.ResponseWriter, name string, phase int) {
	var items []item
	switch name {
	case "wire":
		items = []item{
			{"Port strike paralyses Rotterdam as dockers walk out", "Dockers stopped work at Europe's largest port.", "https://wire.example.org/port-strike"},
			{"Strikers gather outside parliament in Lisbon", "Public sector workers marched to parliament.", "https://wire.example.org/lisbon"},
			{"Central bank holds interest rates steady", "The bank left its main rate unchanged.", "https://wire.example.org/rates"},
		}
	case "journal":
		items = []item{
			{"Port strike paralyses Rotterdam as dockers walk out again", "Les dockers ont cessé le travail.", "https://journal.example.org/greve-port"},
			{"La banque centrale maintient ses taux d'intérêt", "Le taux directeur ne change pas.", "https://journal.example.org/taux"},
		}
	case "late":
		if phase >= 3 {
			// In the first article's language, so as close to it as the
			// same-language bar asks, restart or not.
			items = []item{{"Port strike paralyses Rotterdam as all dockers walk out", "Dockers stopped work at Europe's largest port.", "https://late.example.org/port"}}
		}
	default:
		if phase == 2 && strings.HasPrefix(name, "outlet") {
			// Each outlet words it its own way: a copy of another's title
			// would count as that outlet.
			title := quakeTitle + " " + quakeWords[name]
			items = []item{{title, "A powerful earthquake struck off the coast.", "https://" + name + ".example.org/quake"}}
		}
	}
	pub := w.now.Add(-10 * time.Minute).Format(time.RFC1123Z)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>` + name + `</title>`)
	for _, it := range items {
		fmt.Fprintf(&b, "<item><title>%s</title><link>%s</link><description>%s</description><pubDate>%s</pubDate></item>",
			xmlEscape(it.title), it.link, xmlEscape(it.summary), pub)
	}
	b.WriteString("</channel></rss>")
	rw.Header().Set("Content-Type", "application/rss+xml")
	io.WriteString(rw, b.String())
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// feeds are the RSS feeds of the fake world.
func (w *world) feeds() []source.Feed {
	fs := []source.Feed{
		{URL: w.srv.URL + "/rss/wire", Name: "Wire", Country: "US", Lang: "en", Topics: []string{"economy"}},
		{URL: w.srv.URL + "/rss/journal", Name: "Journal", Country: "FR", Lang: "fr"},
		{URL: w.srv.URL + "/rss/late", Name: "Late", Country: "DE", Lang: "en"},
	}
	for _, o := range quakeOutlets {
		fs = append(fs, source.Feed{URL: w.srv.URL + "/rss/" + o.name, Name: o.name, Country: o.country, Lang: o.lang})
	}
	return fs
}

// sources are the real sources, pointed at the fake world.
func (w *world) sources() []model.Source {
	quiet := source.WithLogger(slog.New(slog.DiscardHandler))
	return []model.Source{
		source.NewGDELT(source.WithBaseURL(w.srv.URL+"/gdelt"), quiet),
		source.NewRSS(w.feeds(), quiet),
		source.NewHN(source.WithBaseURL(w.srv.URL+"/hn"), quiet),
		source.NewArxiv(source.WithBaseURL(w.srv.URL+"/arxiv"), quiet),
	}
}

// sismo is one run of sismo: what cmd/sismo wires, with the hash embedder.
type sismo struct {
	st  *store.Store
	cl  *cluster.Clusterer
	eng *engine.Engine
	srv *mcpserver.Server
}

// start wires sismo on the database. The engine is warm: no cold-start quiet
// hours, unless opts say otherwise.
func start(t testing.TB, w *world, db string, opts ...func(*engine.Options)) *sismo {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	cl := cluster.New(st, embed.NewHash(512), cluster.Options{})
	if err := cl.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s := &sismo{st: st, cl: cl}
	s.srv = mcpserver.New(mcpserver.Options{Store: st, Status: func() engine.Status { return s.eng.Status() }, Version: "test"})
	o := engine.Options{Sources: w.sources(), Store: st, Clusterer: cl, OnRisen: s.srv.Risen, ColdQuiet: -1,
		OnChanged: func(ctx context.Context, evs []model.Event) {
			if err := s.srv.Watches().Changed(ctx, evs); err != nil {
				t.Errorf("watch: %v", err)
			}
		},
		Logf: func(f string, a ...any) { t.Logf(f, a...) }}
	for _, f := range opts {
		f(&o)
	}
	s.eng = engine.New(o)
	return s
}

// client connects a real MCP client over in-memory transports.
func (s *sismo) client(t testing.TB, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	stt, ct := mcp.NewInMemoryTransports()
	ss, err := s.srv.MCP().Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "test"}, opts).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// call calls a tool and decodes its structured output into out.
func call(t testing.TB, cs *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: tool error: %v", name, text(res.Content))
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, raw)
	}
}

func text(cs []mcp.Content) string {
	var b strings.Builder
	for _, c := range cs {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// read reads a resource as JSON into out.
func read(t testing.TB, cs *mcp.ClientSession, uri string, out any) {
	t.Helper()
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(res.Contents) != 1 {
		t.Fatalf("read %s: %d contents", uri, len(res.Contents))
	}
	if err := json.Unmarshal([]byte(res.Contents[0].Text), out); err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
}

// count counts rows straight from the database file.
func count(t testing.TB, db, query string) int {
	t.Helper()
	d, err := sql.Open("sqlite", "file:"+db+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	if err := d.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}
