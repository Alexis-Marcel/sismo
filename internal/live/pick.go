package live

import (
	"cmp"
	"slices"
	"strings"
)

// Query says what a story is about, to pick its channels.
type Query struct {
	Places    []string // countries the story is about, most cited first
	Countries []string // its outlets' countries
	Langs     []string // its languages
	Topic     string   // its topic, "" if none
	Country   string   // the country the asker wants, "" for any
	Lang      string   // the language the asker wants, "" for any
}

// Pick is one picked channel, with why.
type Pick struct {
	Channel
	Status
	Why   string // what made it relevant: "about UA", "in fr", "international"
	score float64
}

// Rank orders the channels by relevance to the query: a channel of a country
// the story is about first (its first places weigh most), then one covering
// that region, one of the asked country or language, the story's outlet
// countries and languages, and international channels. Channels live now go
// before others; known to be off air, last. status gives each one's status.
func Rank(chs []Channel, q Query, status func(key string) Status) []Pick {
	q.Country, q.Lang, q.Topic = strings.ToUpper(q.Country), strings.ToLower(q.Lang), strings.ToLower(q.Topic)
	out := make([]Pick, 0, len(chs))
	for _, ch := range chs {
		if ch.Topic != "" && ch.Topic != q.Topic {
			continue
		}
		p := Pick{Channel: ch, Status: status(ch.Key)}
		var why []string
		for i, place := range q.Places[:min(len(q.Places), 5)] {
			w := float64(6 - i)
			switch {
			case strings.EqualFold(ch.Country, place):
				p.score += w
			case slices.Contains(ch.Covers, strings.ToUpper(place)):
				p.score += w / 2
			default:
				continue
			}
			why = append(why, "about "+strings.ToUpper(place))
			break
		}
		switch {
		case q.Country == "":
		case ch.Country == q.Country:
			p.score += 8
			why = append(why, "from "+q.Country)
		case slices.Contains(ch.Covers, q.Country):
			p.score += 4
			why = append(why, "covers "+q.Country)
		}
		if q.Lang != "" && ch.Lang == q.Lang {
			p.score += 5
			why = append(why, "in "+q.Lang)
		}
		if slices.ContainsFunc(q.Countries, func(c string) bool { return strings.EqualFold(c, ch.Country) }) {
			p.score++
		}
		if slices.Contains(q.Langs, ch.Lang) {
			p.score++
		}
		if ch.Topic != "" {
			p.score += 6
			why = append(why, ch.Topic)
		}
		if ch.International {
			p.score += 2
			if len(why) == 0 {
				why = append(why, "international")
			}
		}
		switch {
		case p.Live:
			p.score += 3
		case !p.Checked.IsZero() && p.Err == "":
			p.score -= 20 // off air
		}
		p.Why = strings.Join(why, ", ")
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b Pick) int { return cmp.Compare(b.score, a.score) })
	return out
}
