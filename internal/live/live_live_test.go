package live

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveChannels checks every channel of the table against YouTube itself.
// SISMO_LIVE=1 go test -run TestLiveChannels -v ./internal/live
func TestLiveChannels(t *testing.T) {
	if os.Getenv("SISMO_LIVE") != "1" {
		t.Skip("SISMO_LIVE=1 to check the channels on YouTube")
	}
	c := NewChecker(Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c.Check(ctx, Channels)
	live := 0
	for _, ch := range Channels {
		st := c.Status(ch.Key)
		if st.Live {
			live++
		}
		t.Logf("%-14s live=%-5v embed=%-5v video=%-11s err=%q %s", ch.Key, st.Live, st.Embeddable, st.VideoID, st.Err, st.Title)
	}
	if live < len(Channels)/2 {
		t.Fatalf("only %d of %d channels live", live, len(Channels))
	}
}
