package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// LocalEvent is an event and how many distinct outlets of the asked
// countries cover it.
type LocalEvent struct {
	model.Event
	Local int
}

// EventsByOutletCountry returns the events seen since then that outlets of
// these countries (ISO alpha-2) cover, the most such outlets first, then the
// highest score; centroids are left out. It is not part of model.Store: the
// briefing asks for it when the store has it.
func (s *Store) EventsByOutletCountry(ctx context.Context, countries []string, since time.Time, limit int) ([]LocalEvent, error) {
	if len(countries) == 0 {
		return nil, nil
	}
	up := make([]string, len(countries))
	for i, c := range countries {
		up[i] = strings.ToUpper(c)
	}
	raw, err := json.Marshal(up)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT a.event_id, count(DISTINCT a.source) AS local FROM articles a
		JOIN events e ON e.id = a.event_id -- "+" keeps the planner on the country index
		WHERE +a.event_id > 0 AND e.last_seen >= ? AND a.country IN (SELECT value FROM json_each(?))
		GROUP BY a.event_id ORDER BY local DESC, e.score DESC LIMIT ?`, ms(since), string(raw), limit)
	if err != nil {
		return nil, err
	}
	var ids []int64
	local := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		ids, local[id] = append(ids, id), n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	evs, err := s.EventsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]model.Event, len(evs))
	for _, e := range evs {
		byID[e.ID] = e
	}
	out := make([]LocalEvent, 0, len(ids))
	for _, id := range ids {
		if e, ok := byID[id]; ok {
			out = append(out, LocalEvent{Event: e, Local: local[id]})
		}
	}
	return out, nil
}
