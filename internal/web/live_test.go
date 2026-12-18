package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Alexis-Marcel/sismo/internal/live"
)

// fakeYouTube serves every channel's /live page as off air, but the one of
// liveID which streams; it counts the checks of that one.
func fakeYouTube(t *testing.T, liveID string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	on, err := os.ReadFile("testdata/live.html")
	if err != nil {
		t.Fatal(err)
	}
	off, err := os.ReadFile("testdata/channel.html")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/channel/"+liveID+"/live" {
			hits.Add(1)
			w.Write(on)
			return
		}
		w.Write(off)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

type liveResp struct {
	Channels []liveChannel `json:"channels"`
}

func TestLive(t *testing.T) {
	// the event (fakeStore's 7) has outlets in FR and GB: a French
	// international channel ranks high; make it the one live.
	want := live.Rank(live.Channels, live.Query{Countries: []string{"FR", "GB"}}, func(string) live.Status { return live.Status{} })[0].Channel
	yt, hits := fakeYouTube(t, want.YouTube)
	ts, _ := serve(t, Options{Live: live.NewChecker(live.Options{Base: yt.URL})})
	var got liveResp
	if code := getJSON(t, ts.URL+"/api/live/7", &got); code != 200 {
		t.Fatal(code)
	}
	if len(got.Channels) == 0 || len(got.Channels) > liveShown {
		t.Fatalf("%+v", got)
	}
	best := got.Channels[0]
	if best.Name != want.Name || best.State != "live" || !strings.HasPrefix(best.Embed, "https://www.youtube-nocookie.com/embed/") ||
		strings.Contains(best.Embed, "live_stream") || best.NowShowing == "" {
		t.Errorf("the live channel first, embeddable without cookies: %+v", best)
	}
	for _, c := range got.Channels[1:] {
		if c.State == "live" || c.Embed != "" {
			t.Errorf("others not live, not embedded: %+v", c)
		}
	}
	// checked once, then cached
	getJSON(t, ts.URL+"/api/live/7", &got)
	if n := hits.Load(); n != 1 || got.Channels[0].Name != want.Name {
		t.Errorf("the live channel checked %d times; best %+v", n, got.Channels[0])
	}
	if code := getJSON(t, ts.URL+"/api/live/99", nil); code != 404 {
		t.Errorf("unknown event: %d", code)
	}
}

// Without network, the channels come back unchecked and none embeds.
func TestLiveOffline(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	ts, _ := serve(t, Options{Live: live.NewChecker(live.Options{Base: dead.URL})})
	var got liveResp
	if code := getJSON(t, ts.URL+"/api/live/7", &got); code != 200 {
		t.Fatal(code)
	}
	if len(got.Channels) == 0 {
		t.Fatal("no channel")
	}
	for _, c := range got.Channels {
		if c.State != "unknown" || c.Embed != "" || c.WatchURL == "" {
			t.Errorf("%+v", c)
		}
	}
}
