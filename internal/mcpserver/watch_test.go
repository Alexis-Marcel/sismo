package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client adds a watch, subscribes to it, hears a new matching story and
// reads it with new.
func TestWatch(t *testing.T) {
	st := world()
	srv, c := connect(t, st, nil)
	ctx := context.Background()

	if msg := c.call("world_watch", map[string]any{"action": "add", "name": "x", "query": " , "}, &watchResult{}); msg == "" {
		t.Fatal("empty query accepted")
	}
	var res watchResult
	if msg := c.call("world_watch", map[string]any{"action": "add", "name": "geneva", "query": "Genève, quake coast"}, &res); msg != "" {
		t.Fatal(msg)
	}
	// The summit already matches (a French headline), the quake has 2 outlets only.
	if len(res.Watches) != 1 || res.Watches[0].URI != "world://watch/geneva" || res.Watches[0].Matches != 1 || res.Watches[0].MinSources != 3 {
		t.Fatalf("add %+v", res)
	}
	tpl, err := c.cs.ListResourceTemplates(ctx, nil)
	if err != nil || len(tpl.ResourceTemplates) != 1 || tpl.ResourceTemplates[0].URITemplate != "world://watch/{name}" {
		t.Fatalf("templates %+v %v", tpl, err)
	}
	uri := "world://watch/geneva"
	if err := c.cs.Subscribe(ctx, &mcp.SubscribeParams{URI: uri}); err != nil {
		t.Fatal(err)
	}

	// The subscription may be registered just after Subscribe returns:
	// stories about Geneva come until one is heard.
	heard := func() int {
		c.mu.Lock()
		defer c.mu.Unlock()
		n := 0
		for _, u := range c.heard {
			if u == uri {
				n++
			}
		}
		return n
	}
	deadline := time.Now().Add(5 * time.Second)
	for id := int64(100); heard() == 0; id++ {
		e := model.Event{ID: id, Title: "Genève, encore", Sources: 3, LastSeen: now}
		st.events = append(st.events, e)
		if err := srv.Watches().Changed(ctx, []model.Event{e}); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("no notification")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The quake reaches 3 outlets.
	n := heard()
	st.events[1].Sources = 3
	if err := srv.Watches().Changed(ctx, []model.Event{st.events[1]}); err != nil {
		t.Fatal(err)
	}
	for heard() == n {
		if time.Now().After(deadline) {
			t.Fatal("no notification for the quake")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Told once per story.
	srv.Watches().Changed(ctx, []model.Event{st.events[1]})

	read, err := c.cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatal(err)
	}
	var doc watchDoc
	if err := json.Unmarshal([]byte(read.Contents[0].Text), &doc); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(doc.New, []int64{2}) || len(doc.Events) < 3 || doc.Events[0].ID != 2 || doc.Events[0].Matched == "" || doc.Watch.Notified == "" {
		t.Fatalf("doc %+v", doc)
	}
	if _, err := c.cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "world://watch/none"}); err == nil {
		t.Fatal("unknown watch read")
	}

	res = watchResult{}
	c.call("world_watch", map[string]any{"action": "list"}, &res)
	if len(res.Watches) != 1 || res.Watches[0].Matches < 3 {
		t.Fatalf("list %+v", res)
	}
	res = watchResult{}
	c.call("world_watch", map[string]any{"action": "remove", "name": "geneva"}, &res)
	if !res.Removed {
		t.Fatalf("remove %+v", res)
	}
	if msg := c.call("world_watch", map[string]any{"action": "watch"}, &res); msg == "" {
		t.Fatal("unknown action accepted")
	}
}
