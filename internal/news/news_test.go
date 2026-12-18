package news

import (
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func TestCopyKey(t *testing.T) {
	if a, b := CopyKey("Grève à l'usine — Écoutez!"), CopyKey("greve a l usine ecoutez"); a != b {
		t.Errorf("%q != %q", a, b)
	}
}

func TestByCountry(t *testing.T) {
	arts := []model.Article{
		{Country: "", Source: "x.example.org"},
		{Country: "FR", Source: "a.example.org"},
		{Country: "DE", Source: "b.example.org"},
		{Country: "FR", Source: "a.example.org"},
		{Country: "DE", Source: "c.example.org"},
		{Country: "US", Source: "d.example.org"},
	}
	var got []string
	for _, g := range ByCountry(arts) {
		got = append(got, g.Country)
	}
	if want := []string{"DE", "FR", "US", ""}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
	if g := ByCountry(arts)[1]; g.Outlets != 1 || len(g.Articles) != 2 {
		t.Errorf("FR group %+v", g)
	}
}

func TestOutletsFirstAndUniq(t *testing.T) {
	arts := []model.Article{
		{Source: "a", Title: "One"}, {Source: "a", Title: "Two"}, {Source: "b", Title: "one!"},
	}
	var got []string
	for _, a := range OutletsFirst(arts) {
		got = append(got, a.Title)
	}
	if want := []string{"One", "one!", "Two"}; !slices.Equal(got, want) {
		t.Errorf("outlets first %q, want %q", got, want)
	}
	uniq, copies := Uniq(arts)
	if len(uniq) != 2 || copies[CopyKey("One")] != 2 {
		t.Errorf("uniq %v copies %v", uniq, copies)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"14d": 14 * 24 * time.Hour, "1.5d": 36 * time.Hour, " 72h ": 72 * time.Hour, "90m": 90 * time.Minute} {
		if d, err := ParseDuration(in); err != nil || d != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", in, d, err, want)
		}
	}
	for _, bad := range []string{"", "0d", "-3h", "xd", "soon"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Errorf("ParseDuration(%q) accepted", bad)
		}
	}
}
