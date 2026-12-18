package story

import (
	"testing"
	"time"
)

func TestViewHelpers(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	es := []Entry{
		{EventID: 1, StoryID: 1, Sources: 5, FirstSeen: now.Add(-30 * time.Hour)},
		{EventID: 2, StoryID: 1, Sources: 9, FirstSeen: now.Add(-2 * time.Hour)},
		{EventID: 3, StoryID: 1, Sources: 3, FirstSeen: now.Add(-1 * time.Hour)},
		{EventID: 4, StoryID: 2, Sources: 1, FirstSeen: now.Add(-50 * time.Hour)},
	}
	by := ByStory(es)
	if len(by[1]) != 3 || len(by[2]) != 1 {
		t.Fatalf("by story: %v", by)
	}
	if got := Latest(by[1]); got != 3 {
		t.Errorf("latest = %d, want 3", got)
	}
	if got := Latest(nil); got != 0 {
		t.Errorf("latest of none = %d", got)
	}
	lines := []Line{{ID: 2, LastSeen: now}, {ID: 1, LastSeen: now.Add(-time.Hour)}}
	Rank(lines, by, now)
	if lines[0].ID != 1 {
		t.Errorf("rank: %v first, want the active story 1", lines[0].ID)
	}
	days := Days(by[1], 1)
	if len(days) != 2 || days[0].Day != "2026-12-18" || days[1].Day != "2026-12-17" {
		t.Fatalf("days: %+v", days)
	}
	if d := days[0]; d.Sources != 12 || len(d.Entries) != 1 || d.Entries[0].EventID != 2 || d.More != 1 {
		t.Errorf("today: %+v", d)
	}
}
