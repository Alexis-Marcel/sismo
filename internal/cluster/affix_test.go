package cluster

import "testing"

func TestAffixesStripOutletFrames(t *testing.T) {
	var x affixes
	titles := []struct{ source, title string }{
		{"pravda.example.org", "Christmas trees on sale: the prices - News of the City"},
		{"pravda.example.org", "The city budget will pass 7 billion - News of the City"},
		{"china.example.org", "Reusable rocket lands vertically_News channel_China Net"},
		{"china.example.org", "Exam board reminds candidates of the rain_News channel_China Net"},
		{"police.example.org", "Police news Rhine county: Weinheim: search called off"},
		{"police.example.org", "Police news Rhine county: Hagen: road works on the A46"},
		{"sanremonews.it", "Concert at the theatre - Sanremonews.it"},
		{"other.example.org", "Peace talks resume - analysis"},
	}
	for _, a := range titles {
		x.observe(a.source, a.title)
	}
	want := []string{
		"Christmas trees on sale: the prices",
		"The city budget will pass 7 billion",
		"Reusable rocket lands vertically",
		"Exam board reminds candidates of the rain",
		"Weinheim: search called off",
		"Hagen: road works on the A46",
		"Concert at the theatre",
		"Peace talks resume - analysis", // seen once: kept
	}
	for i, a := range titles {
		if got := x.strip(a.source, a.title); got != want[i] {
			t.Errorf("strip(%q) = %q, want %q", a.title, got, want[i])
		}
	}
	// A title that is only a repeated frame is kept whole.
	x.observe("a.example.org", "Opinion - Paper")
	x.observe("a.example.org", "Opinion - Paper")
	if got := x.strip("a.example.org", "Opinion - Paper"); got == "" {
		t.Error("stripped to nothing")
	}
}

// A batch that failed to embed takes its titles' counts back.
func TestAffixUnobserve(t *testing.T) {
	var x affixes
	for range 3 {
		x.observe("example.org", "A story - Example News")
		x.unobserve("example.org", "A story - Example News")
	}
	if len(x.n) != 0 {
		t.Fatalf("counts left: %v", x.n)
	}
}
