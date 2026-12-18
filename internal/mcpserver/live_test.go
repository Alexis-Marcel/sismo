package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Alexis-Marcel/sismo/internal/live"
)

const nhkLive = `<html><head><meta name="title" content="LIVE: NHK WORLD-JAPAN News"></head><script>var ytInitialPlayerResponse = ` +
	`{"playabilityStatus":{"status":"OK","playableInEmbed":true},"videoDetails":{"videoId":"IimtbuqYIE8","isLive":true}};</script></html>`

const offAir = `<html><script>var ytInitialData = {"header":{}};</script></html>`

func TestWorldLive(t *testing.T) {
	var hits atomic.Int32
	yt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if strings.Contains(r.URL.Path, "UCSPEjw8F2nQDtmUKPFNF7_A") { // NHK WORLD-JAPAN
			w.Write([]byte(nhkLive))
			return
		}
		w.Write([]byte(offAir))
	}))
	defer yt.Close()
	old := newLiveChecker
	newLiveChecker = func() *live.Checker { return live.NewChecker(live.Options{Base: yt.URL}) }
	t.Cleanup(func() { newLiveChecker = old })
	_, c := connect(t, world(), nil)

	// A quake in Japan: NHK first, live, playing its live video.
	var out liveOut
	if e := c.call("world_live", map[string]any{"event_id": 2, "limit": 3}, &out); e != "" {
		t.Fatal(e)
	}
	if out.Event == nil || out.Event.ID != 2 || len(out.Channels) != 3 {
		t.Fatalf("%+v", out)
	}
	nhk := out.Channels[0]
	if nhk.Name != "NHK WORLD-JAPAN" || nhk.LiveNow == nil || !*nhk.LiveNow || nhk.NowShowing != "LIVE: NHK WORLD-JAPAN News" ||
		nhk.EmbedURL != "https://www.youtube.com/embed/IimtbuqYIE8" || nhk.Embeddable == nil || !*nhk.Embeddable || !strings.Contains(nhk.Why, "about JP") {
		t.Fatalf("nhk %+v", nhk)
	}
	if hits.Load() > 6 {
		t.Fatalf("checked %d channels for 3 wanted", hits.Load())
	}

	// No event, a language: checked off air channels sink below unchecked ones.
	out = liveOut{}
	if e := c.call("world_live", map[string]any{"lang": "fr"}, &out); e != "" {
		t.Fatal(e)
	}
	if len(out.Channels) != 5 || out.Event != nil {
		t.Fatalf("%+v", out)
	}
	for _, ch := range out.Channels {
		if ch.WatchURL == "" || ch.EmbedURL == "" {
			t.Fatalf("%+v", ch)
		}
	}

	if e := c.call("world_live", map[string]any{"event_id": 99}, &out); !strings.Contains(e, "no event 99") {
		t.Fatalf("unknown event: %q", e)
	}
}
