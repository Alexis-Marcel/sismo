package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/live"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

const (
	liveCheck = 6 * time.Second // how long a request waits for YouTube
	liveShown = 4               // channels a request returns
)

// liveChannel is one channel to watch a story on.
type liveChannel struct {
	Name       string `json:"name"`
	Country    string `json:"country"`
	Lang       string `json:"lang"`
	Why        string `json:"why"`
	State      string `json:"state"` // "live", "off" (checked, not streaming) or "unknown" (could not check)
	NowShowing string `json:"now_showing,omitempty"`
	Embed      string `json:"embed,omitempty"` // a privacy-enhanced iframe URL, when live and embeddable
	WatchURL   string `json:"watch_url"`
}

// liveFor serves the channels to watch an event live on, the best first:
// those of the countries it is about, then of its outlets, then international
// ones. Their status is checked on demand (cached by the checker) with a short
// timeout; without network every channel is "unknown" and none embeds.
func (o Options) liveFor(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	e, _, err := o.Store.Event(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "no such event", http.StatusNotFound)
			return
		}
		fail(w, err)
		return
	}
	q := live.Query{Places: e.Places, Countries: e.Countries, Langs: e.Langs, Topic: e.Topic}
	picks := live.Rank(live.Channels, q, o.Live.Status)
	cands := make([]live.Channel, 0, 2*liveShown)
	for _, p := range picks[:min(len(picks), 2*liveShown)] {
		cands = append(cands, p.Channel)
	}
	ctx, cancel := context.WithTimeout(r.Context(), liveCheck)
	o.Live.Check(ctx, cands)
	cancel()
	picks = live.Rank(live.Channels, q, o.Live.Status)
	out := make([]liveChannel, 0, liveShown)
	for _, p := range picks[:min(len(picks), liveShown)] {
		out = append(out, liveOf(p))
	}
	send(w, map[string]any{"event": id, "channels": out})
}

func liveOf(p live.Pick) liveChannel {
	c := liveChannel{Name: p.Name, Country: p.Country, Lang: p.Lang, Why: p.Why, State: "unknown", WatchURL: p.WatchURL()}
	switch {
	case p.Checked.IsZero() || p.Err != "":
	case !p.Live:
		c.State = "off"
	default:
		c.State, c.NowShowing = "live", p.Title
		c.WatchURL = "https://www.youtube.com/watch?v=" + url.QueryEscape(p.VideoID)
		if p.Embeddable {
			c.Embed = "https://www.youtube-nocookie.com/embed/" + url.PathEscape(p.VideoID)
		}
	}
	return c
}
