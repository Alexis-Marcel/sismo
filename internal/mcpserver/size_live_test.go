package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestSizesLive prints the size of tools/list and of a few tool results on a
// real database: SISMO_LIVE=1 SISMO_LIVE_DB=<a copy of sismo.db>.
func TestSizesLive(t *testing.T) {
	path := os.Getenv("SISMO_LIVE_DB")
	if os.Getenv("SISMO_LIVE") != "1" || path == "" {
		t.Skip("set SISMO_LIVE=1 and SISMO_LIVE_DB")
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(Options{Store: st, Version: "live", Now: time.Now})
	ctx := context.Background()
	stt, ct := mcp.NewInMemoryTransports()
	ss, err := srv.MCP().Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "live"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(tools)
	t.Logf("tools/list: %d bytes", len(raw))
	var top struct {
		Events []struct {
			ID int64 `json:"id"`
		} `json:"events"`
	}
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"world_events", map[string]any{"limit": 40}},
		{"world_events", map[string]any{"limit": 40, "detail": true}},
		{"world_events", map[string]any{}},
		{"world_search", map[string]any{"query": "AI"}},
		{"world_search", map[string]any{"query": "France"}},
		{"world_status", map[string]any{}},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.name, Arguments: c.args})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(res)
		text := ""
		if len(res.Content) > 0 {
			text = res.Content[0].(*mcp.TextContent).Text
		}
		t.Logf("%s %v: result %d bytes, text %d bytes", c.name, c.args, len(raw), len(text))
		if c.name == "world_events" && len(top.Events) == 0 {
			_ = json.Unmarshal([]byte(text), &top)
		}
		if c.name == "world_status" || c.name == "world_search" {
			t.Logf("  %.600s", text)
		}
	}
	for _, e := range top.Events[:min(3, len(top.Events))] {
		for _, name := range []string{"world_event", "world_compare"} {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{"id": e.ID}})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(res)
			t.Logf("%s %d: result %d bytes", name, e.ID, len(raw))
		}
	}
}
