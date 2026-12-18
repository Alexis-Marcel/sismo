package source

import (
	"encoding/json"
	"maps"
	"strconv"
	"time"
)

// The sources implement engine.Stateful: State returns JSON, Restore takes it
// back after a restart, so a restart goes on from where the last run stopped.

// state returns the conditional-GET validators of each URL.
func (c *client) state() map[string][2]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.validators)
}

func (c *client) restore(v map[string][2]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.Copy(c.validators, v)
}

// gdeltState is the last slot read of each stream, by listing file.
type gdeltState map[string]time.Time

// State returns the last slot read of each stream.
func (g *GDELT) State() []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := gdeltState{}
	for _, f := range g.feeds {
		if !f.last.IsZero() {
			st[f.list] = f.last
		}
	}
	b, _ := json.Marshal(st)
	return b
}

// Restore goes on from the slots of an earlier run, no further back than
// gdeltGiveUp: an older backlog would take many fetches to read and is not
// news anymore.
func (g *GDELT) Restore(b []byte) error {
	var st gdeltState
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	floor := g.opts.now().Add(-gdeltGiveUp).Truncate(gdeltSlot)
	for _, f := range g.feeds {
		if t, ok := st[f.list]; ok && !t.IsZero() {
			f.last = t.UTC()
			if f.last.Before(floor) {
				f.last = floor
			}
		}
	}
	return nil
}

// State returns the feeds' validators of conditional GET.
func (s *RSS) State() []byte {
	b, _ := json.Marshal(s.c.state())
	return b
}

// Restore takes back the validators, so unchanged feeds answer 304.
func (s *RSS) Restore(b []byte) error {
	var v map[string][2]string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	s.c.restore(v)
	return nil
}

// State returns the listings' validators of conditional GET.
func (a *Arxiv) State() []byte {
	b, _ := json.Marshal(a.c.state())
	return b
}

// Restore takes back the validators.
func (a *Arxiv) Restore(b []byte) error {
	var v map[string][2]string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	a.c.restore(v)
	return nil
}

// State returns the stories read and when.
func (h *HN) State() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := make(map[string]time.Time, len(h.seen))
	for id, t := range h.seen {
		m[strconv.FormatInt(id, 10)] = t
	}
	b, _ := json.Marshal(m)
	return b
}

// Restore takes back the stories read, so they are not fetched again.
func (h *HN) Restore(b []byte) error {
	var m map[string]time.Time
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, t := range m {
		if id, err := strconv.ParseInt(k, 10, 64); err == nil {
			h.seen[id] = t
		}
	}
	return nil
}
