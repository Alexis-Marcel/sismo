package watch

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Memory is a Store in memory, for tests and stores without watches.
type Memory struct {
	mu      sync.Mutex
	watches map[string]Watch
	matches map[string]map[int64]time.Time
}

// NewMemory makes an empty Memory.
func NewMemory() *Memory {
	return &Memory{watches: map[string]Watch{}, matches: map[string]map[int64]time.Time{}}
}

func (m *Memory) Watches(context.Context) ([]Watch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Watch, 0, len(m.watches))
	for _, w := range m.watches {
		out = append(out, w)
	}
	return out, nil
}

func (m *Memory) PutWatch(_ context.Context, w Watch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watches[w.Name] = w
	return nil
}

func (m *Memory) DeleteWatch(_ context.Context, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.watches[name]
	delete(m.watches, name)
	delete(m.matches, name)
	return ok, nil
}

func (m *Memory) AddMatches(_ context.Context, name string, ids []int64, at time.Time, notified bool) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.matches[name] == nil {
		m.matches[name] = map[int64]time.Time{}
	}
	var added []int64
	for _, id := range ids {
		if _, ok := m.matches[name][id]; !ok {
			m.matches[name][id] = at
			added = append(added, id)
		}
	}
	if notified && len(added) > 0 {
		if w, ok := m.watches[name]; ok {
			w.Notified, w.New = at, added
			m.watches[name] = w
		}
	}
	return added, nil
}

func (m *Memory) Matches(_ context.Context, name string, since time.Time) ([]Match, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Match
	for id, at := range m.matches[name] {
		if !at.Before(since) {
			out = append(out, Match{EventID: id, At: at})
		}
	}
	slices.SortFunc(out, newestFirst)
	return out, nil
}

func newestFirst(a, b Match) int {
	if c := b.At.Compare(a.At); c != 0 {
		return c
	}
	return int(b.EventID - a.EventID)
}
