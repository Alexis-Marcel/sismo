package story_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/Alexis-Marcel/sismo/internal/story"
)

// replay hides the events not yet seen at the replayed time.
type replay struct {
	*store.Store
	now *time.Time
}

func (r replay) ActiveEvents(ctx context.Context, since time.Time) ([]model.Event, error) {
	evs, err := r.Store.ActiveEvents(ctx, since)
	return slices.DeleteFunc(evs, func(e model.Event) bool { return e.FirstSeen.After(*r.now) }), err
}

// TestLiveReplay replays a real database (a COPY: it writes storylines into
// it) hour by hour and prints the top storylines. SISMO_LIVE=1
// SISMO_STORY_DB=<copy> go test -run LiveReplay -v ./internal/story
func TestLiveReplay(t *testing.T) {
	path := os.Getenv("SISMO_STORY_DB")
	if os.Getenv("SISMO_LIVE") != "1" || path == "" {
		t.Skip("set SISMO_LIVE=1 and SISMO_STORY_DB to a copy of a real database")
	}
	ctx := context.Background()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	all, err := st.ActiveEvents(ctx, time.Unix(0, 0))
	if err != nil || len(all) == 0 {
		t.Fatal(err, len(all))
	}
	start, end := all[0].FirstSeen, all[0].LastSeen
	for _, e := range all {
		if e.LastSeen.After(end) {
			end = e.LastSeen
		}
		if e.FirstSeen.Before(start) {
			start = e.FirstSeen
		}
	}
	now := start.Add(time.Hour)
	l := story.NewLinker(story.Options{Store: replay{st, &now}, Now: func() time.Time { return now }})
	for ; !now.After(end.Add(time.Hour)); now = now.Add(time.Hour) {
		if _, err := l.Link(ctx); err != nil {
			t.Fatal(err)
		}
	}
	now = end
	lines, _ := st.Storylines(ctx, now.Add(-7*24*time.Hour))
	type ranked struct {
		l   story.Line
		es  []story.Entry
		act float64
	}
	var rs []ranked
	for _, ln := range lines {
		_, es, _ := st.Storyline(ctx, ln.ID)
		rs = append(rs, ranked{ln, es, story.Activity(es, now)})
	}
	slices.SortFunc(rs, func(a, b ranked) int { return int(b.act - a.act) })
	fmt.Printf("%d storylines; replay %s .. %s\n", len(lines), start.Format(time.RFC3339), end.Format(time.RFC3339))
	for _, r := range rs[:min(15, len(rs))] {
		fmt.Printf("\n#%d day %d %s act=%.0f events=%d sources=%d topic=%s daily=%v\n  %s\n", r.l.ID, story.DayOf(r.l, now),
			story.Trend(r.l, r.es, now), r.act, r.l.Events, r.l.Sources, r.l.Topic, story.Daily(r.es, now, 5), r.l.Title)
		for _, e := range r.es[:min(8, len(r.es))] {
			fmt.Printf("    %s %3d %.90s\n", e.FirstSeen.Format("01-02 15h"), e.Sources, e.Title)
		}
	}
}
