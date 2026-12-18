package mcpserver

import (
	"context"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/live"
)

// newLiveChecker makes world_live's checker; tests point it at a fake YouTube.
var newLiveChecker = func() *live.Checker { return live.NewChecker(live.Options{}) }

type liveIn struct {
	EventID int64  `json:"event_id,omitempty" jsonschema:"the story to watch, from world_events: picks channels of the countries it is about, then of its outlets"`
	Country string `json:"country,omitempty" jsonschema:"prefer channels of this country (ISO alpha-2, e.g. UA)"`
	Lang    string `json:"lang,omitempty" jsonschema:"prefer channels in this language (ISO 639-1, e.g. fr): the user's own language"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many channels, default 5, at most 15"`
}

type liveChannelOut struct {
	Name       string `json:"name"`
	Country    string `json:"country"`
	Lang       string `json:"lang"`
	LiveNow    *bool  `json:"live_now,omitempty" jsonschema:"streaming right now; absent when it could not be checked"`
	NowShowing string `json:"now_showing,omitempty" jsonschema:"the title of what it streams now"`
	WatchURL   string `json:"watch_url" jsonschema:"opens the live stream on YouTube"`
	EmbedURL   string `json:"embed_url" jsonschema:"plays it in an iframe"`
	Embeddable *bool  `json:"embeddable,omitempty" jsonschema:"false when the broadcaster forbids playing it in an iframe: give watch_url"`
	Why        string `json:"why,omitempty" jsonschema:"why it was picked"`
	Checked    string `json:"checked,omitempty"`
}

type liveOut struct {
	Event    *eventOut        `json:"event,omitempty"`
	Channels []liveChannelOut `json:"channels"`
}

func (s *Server) addLive() { addLiveTool(s, newLiveChecker()) }

func addLiveTool(s *Server, chk *live.Checker) {
	tool(s, "world_live", "Live TV news",
		"Live TV news channels to watch a story as it happens: official broadcasters' free 24/7 streams (France 24, franceinfo, "+
			"Al Jazeera, DW, Euronews, Sky News, NHK World, CNA, ABC, CBS, NBC and more, about 50, in 15 languages). "+
			"Use it when the user asks what is happening and wants to see it (\"show me\", \"put the news on\"), or when a story is breaking: "+
			"give event_id to get the channels of the countries the story is about first, then of its outlets, then international ones; "+
			"lang to prefer the user's language. Each comes with whether it is live now and what it shows (checked at most every 30 min), "+
			"a watch URL and an embed URL for an iframe. Show the first one live; offer the others.",
		func(ctx context.Context, in liveIn) (liveOut, error) {
			q := live.Query{Country: country(in.Country), Lang: in.Lang}
			var out liveOut
			if in.EventID != 0 {
				e, _, err := s.event(ctx, in.EventID)
				if err != nil {
					return liveOut{}, err
				}
				q.Places, q.Countries, q.Langs, q.Topic = e.Places, e.Countries, e.Langs, e.Topic
				eo := eventOf(e)
				out.Event = &eo
			}
			n := limit(in.Limit, 5, 15)
			picks := live.Rank(live.Channels, q, chk.Status)
			// Check the likely ones (a few seconds at most), then rank again.
			cands := make([]live.Channel, 0, 2*n)
			for _, p := range picks[:min(len(picks), 2*n)] {
				cands = append(cands, p.Channel)
			}
			cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			chk.Check(cctx, cands)
			cancel()
			picks = live.Rank(live.Channels, q, chk.Status)
			out.Channels = make([]liveChannelOut, 0, n)
			for _, p := range picks[:min(len(picks), n)] {
				out.Channels = append(out.Channels, liveChannelOf(p))
			}
			return out, nil
		})
}

func liveChannelOf(p live.Pick) liveChannelOut {
	o := liveChannelOut{Name: p.Name, Country: p.Country, Lang: p.Lang, WatchURL: p.WatchURL(), EmbedURL: p.EmbedURL(), Why: p.Why}
	if p.Checked.IsZero() || p.Err != "" {
		return o
	}
	o.LiveNow, o.Checked = &p.Live, stamp(p.Checked)
	if p.Live {
		o.NowShowing, o.Embeddable = p.Title, &p.Embeddable
		o.WatchURL = "https://www.youtube.com/watch?v=" + p.VideoID
		o.EmbedURL = "https://www.youtube.com/embed/" + p.VideoID
	}
	return o
}
