package source

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLive fetches every default source once and prints what it got.
// Run with SISMO_LIVE=1.
func TestLive(t *testing.T) {
	if os.Getenv("SISMO_LIVE") != "1" {
		t.Skip("set SISMO_LIVE=1 to fetch the real sources")
	}
	for _, src := range Defaults("live-test") {
		t.Run(src.Name(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			start := time.Now()
			arts, err := src.Fetch(ctx)
			if err != nil {
				t.Errorf("%s: %v", src.Name(), err)
			}
			langs, countries, places := map[string]int{}, map[string]int{}, 0
			for _, a := range arts {
				langs[a.Lang]++
				countries[a.Country]++
				if len(a.Places) > 0 {
					places++
				}
			}
			t.Logf("%s: %d articles in %s, %d with places, %d languages, %d outlet countries",
				src.Name(), len(arts), time.Since(start).Round(time.Millisecond), places, len(langs), len(countries))
			for i, a := range arts {
				if i == 3 {
					break
				}
				t.Logf("  [%s %s %s] %s (%s)", a.Lang, a.Country, a.Source, a.Title, a.URL)
			}
			if len(arts) == 0 {
				t.Errorf("%s: no article", src.Name())
			}
		})
	}
}
