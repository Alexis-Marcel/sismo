package mcpserver

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/brief"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

func TestBriefAndProfiles(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sismo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	e := model.Event{Title: "Rail strike", Topic: "politics", FirstSeen: now, LastSeen: now, Countries: []string{"FR"}, Places: []string{"FR"}, Sources: 1}
	if err := st.SaveEvent(ctx, &e); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Store: st, Version: "test"})
	yes := true
	if _, err := s.profile(ctx, profileIn{Action: "set", Name: "sam", Country: "fr", Neighbors: &yes, Interests: []string{"maths"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.profile(ctx, profileIn{Action: "set", Name: "sam", Interests: []string{"maths", "tech"}})
	if err != nil || len(got.Profiles) != 1 || got.Profiles[0].Country != "FR" || !got.Profiles[0].Neighbors || len(got.Profiles[0].Interests) != 2 {
		t.Fatalf("merge: %+v %v", got, err)
	}
	b, err := brief.Build(ctx, st, nil, brief.Params{Profile: "sam"})
	if err != nil {
		t.Fatal(err)
	}
	out := s.briefOut(ctx, b)
	if out.Country != "FR" || len(out.Sections) != 5 || len(out.Sections[1].Events) != 1 || out.Sections[1].Events[0].ID != e.ID || out.Sections[1].Events[0].Why == "" {
		t.Fatalf("brief %+v", out)
	}
	if got, _ := s.profile(ctx, profileIn{Action: "list"}); len(got.Profiles) != 1 {
		t.Fatalf("list %+v", got)
	}
	if got, err := s.profile(ctx, profileIn{Action: "delete", Name: "sam"}); err != nil || !got.Deleted {
		t.Fatalf("delete %+v %v", got, err)
	}
	if _, err := s.profile(ctx, profileIn{Action: "get", Name: "sam"}); err == nil {
		t.Fatal("deleted profile still there")
	}
}
