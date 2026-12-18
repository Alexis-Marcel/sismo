package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const watchURIPrefix = "world://watch/"

// watchStorer is a store that keeps watches: sismo's SQLite store.
type watchStorer interface {
	Watches() (watch.Store, error)
}

type watchIn struct {
	Action     string `json:"action" jsonschema:"add, remove or list"`
	Name       string `json:"name,omitempty" jsonschema:"the watch's name: lowercase letters, digits, - or _ (add, remove)"`
	Query      string `json:"query,omitempty" jsonschema:"words that must all appear as whole words in a headline; commas (or OR) separate alternatives: 'MiCA, crypto regulation' is MiCA OR (crypto AND regulation); capitals match only capitals"`
	Topic      string `json:"topic,omitempty" jsonschema:"only stories of this topic"`
	Place      string `json:"place,omitempty" jsonschema:"only stories about this country (ISO alpha-2)"`
	MinSources int    `json:"min_sources,omitempty" jsonschema:"distinct outlets a story needs to match; default 3"`
}

type watchOut struct {
	Name       string `json:"name"`
	URI        string `json:"uri"`
	Query      string `json:"query"`
	Topic      string `json:"topic,omitempty"`
	Place      string `json:"place,omitempty"`
	MinSources int    `json:"min_sources"`
	Matches    int    `json:"matches_48h"`
	Notified   string `json:"notified,omitempty"`
}

type watchResult struct {
	Watches []watchOut `json:"watches,omitempty"`
	Removed bool       `json:"removed,omitempty"`
}

// watchEvent is a story a watch matched: its brief and when it matched.
type watchEvent struct {
	Matched string `json:"matched"`
	eventBrief
}

type watchDoc struct {
	Watch   watchOut     `json:"watch"`
	Updated string       `json:"updated"`
	New     []int64      `json:"new"` // the ids told in the last notification
	Events  []watchEvent `json:"events"`
}

// addWatch makes the watcher on the store's watches (in memory when the store
// keeps none) and adds world_watch and world://watch/{name}.
func (s *Server) addWatch() {
	ctx := context.Background()
	var ws watch.Store = watch.NewMemory()
	if st, ok := s.st.(watchStorer); ok {
		got, err := st.Watches()
		if err != nil {
			log.Printf("watches kept in memory: %v", err)
		} else {
			ws = got
		}
	}
	w, err := watch.New(ctx, s.st, ws, s.now)
	if err != nil {
		log.Printf("watches: %v", err)
		return
	}
	s.watches = w
	w.OnMatch(func(name string, _ []int64) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			uri := watchURIPrefix + name
			if err := s.mcp.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: uri}); err != nil {
				log.Printf("notify %s: %v", uri, err)
			}
		}()
	})

	no := false
	mcp.AddTool(s.mcp, &mcp.Tool{Name: "world_watch", Title: "Watch subjects",
		Description: "The user's radar: named watches on subjects that matter to them (their projects, a market, a country). " +
			"action add {name, query, topic?, place?, min_sources?} creates or replaces one; list shows them; remove {name} drops one. " +
			"A story matches when one of its headlines holds the query's words and enough outlets (min_sources, default 3) cover it. " +
			"Each watch is the resource world://watch/{name}: subscribe to it to hear when a new story starts to match; " +
			"reading it gives the matching stories of the last 48h, newest match first, and new: the ids just told.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in watchIn) (*mcp.CallToolResult, any, error) {
			out, err := s.watchTool(ctx, in)
			if err != nil {
				log.Printf("tool=world_watch error=%q", err.Error())
			}
			return nil, out, err
		})

	s.mcp.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: watchURIPrefix + "{name}", Name: "watch", Title: "A watch's stories",
		MIMEType: "application/json",
		Description: "The stories a watch (world_watch) matched in the last 48 hours, newest match first, same shape as world_events " +
			"with matched; new lists the ids of the last notification. Subscribe to hear each new match."},
		func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			uri := req.Params.URI
			doc, err := s.watchDoc(ctx, strings.TrimPrefix(uri, watchURIPrefix))
			if err != nil {
				return nil, err
			}
			return jsonResource(uri, doc)
		})
}

// Watches is the watcher, for the clusterer's decorator; nil if none.
func (s *Server) Watches() *watch.Watcher { return s.watches }

func (s *Server) watchTool(ctx context.Context, in watchIn) (watchResult, error) {
	if s.watches == nil {
		return watchResult{}, errors.New("watches are not available")
	}
	switch strings.ToLower(strings.TrimSpace(in.Action)) {
	case "add":
		x, err := s.watches.Add(ctx, watch.Watch{Name: in.Name, Query: in.Query, Topic: in.Topic, Place: in.Place, MinSources: in.MinSources})
		if err != nil {
			return watchResult{}, err
		}
		o, err := s.watchOf(ctx, x)
		return watchResult{Watches: []watchOut{o}}, err
	case "remove":
		ok, err := s.watches.Remove(ctx, in.Name)
		return watchResult{Removed: ok}, err
	case "list", "":
		out := watchResult{Watches: []watchOut{}}
		for _, x := range s.watches.List() {
			o, err := s.watchOf(ctx, x)
			if err != nil {
				return watchResult{}, err
			}
			out.Watches = append(out.Watches, o)
		}
		return out, nil
	default:
		return watchResult{}, fmt.Errorf("unknown action %q: add, remove or list", in.Action)
	}
}

func (s *Server) watchOf(ctx context.Context, x watch.Watch) (watchOut, error) {
	ms, err := s.watches.Matches(ctx, x.Name)
	return watchOut{Name: x.Name, URI: watchURIPrefix + x.Name, Query: x.Query, Topic: x.Topic, Place: x.Place,
		MinSources: x.MinSources, Matches: len(ms), Notified: stamp(x.Notified)}, err
}

// maxWatchEvents caps the stories a watch's resource lists.
const maxWatchEvents = 30

func (s *Server) watchDoc(ctx context.Context, name string) (watchDoc, error) {
	if s.watches == nil {
		return watchDoc{}, errors.New("watches are not available")
	}
	x, ok := s.watches.Get(name)
	if !ok {
		return watchDoc{}, mcp.ResourceNotFoundError(watchURIPrefix + name)
	}
	ms, err := s.watches.Matches(ctx, x.Name)
	if err != nil {
		return watchDoc{}, err
	}
	wo, _ := s.watchOf(ctx, x)
	doc := watchDoc{Watch: wo, Updated: stamp(s.now()), New: append([]int64{}, x.New...), Events: []watchEvent{}}
	// The stories just told come first, then the newest matches.
	slices.SortStableFunc(ms, func(a, b watch.Match) int {
		return boolInt(slices.Contains(x.New, b.EventID)) - boolInt(slices.Contains(x.New, a.EventID))
	})
	ids := make([]int64, 0, min(len(ms), maxWatchEvents))
	for _, m := range ms[:min(len(ms), maxWatchEvents)] {
		ids = append(ids, m.EventID)
	}
	evs, err := s.eventsByID(ctx, ids)
	if err != nil {
		return watchDoc{}, err
	}
	now := s.now()
	for _, m := range ms[:len(ids)] {
		e, ok := evs[m.EventID]
		if !ok {
			continue // pruned
		}
		_, arts, err := s.st.Event(ctx, e.ID)
		if err != nil {
			arts = nil
		}
		doc.Events = append(doc.Events, watchEvent{Matched: stamp(m.At), eventBrief: briefOf(e, arts, now)})
	}
	return doc, nil
}
