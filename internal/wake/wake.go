// Package wake wakes the machine that serves sismo's embedding model when
// sismo needs it: a PC with a GPU or a fast CPU that sleeps most of the day.
// It sends a Wake-on-LAN magic packet, posts to an HTTP hook (a Home
// Assistant webhook, a smart plug, a NAS's API), or both.
//
// It wakes the machine when the queue of articles waiting to be grouped
// reaches a threshold while the embedder is unavailable, at most once per
// period, and at fixed times of day (so a morning briefing finds the night's
// news grouped). Then the engine's drain finds the embedder back and empties
// the queue. sismo never puts the machine to sleep: its own idle sleep does.
package wake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultBroadcast is where the magic packet goes by default: the limited
// broadcast address, port 9 (discard).
const DefaultBroadcast = "255.255.255.255:9"

// Options configure a Waker. MAC or URL (or both) say how to wake; State is
// required for the queue rule.
type Options struct {
	MAC       string // the machine's MAC address: send a magic packet
	Broadcast string // where to send it: DefaultBroadcast when empty
	URL       string // an HTTP hook to POST to
	Token     string // bearer token for the hook, may be empty
	Client    *http.Client

	// Queue is how many articles must wait, the embedder unavailable,
	// before a wake: 2000 when zero.
	Queue int
	// Every is the least time between two wakes for the queue: 3 hours when
	// zero.
	Every time.Duration
	// At are fixed times of day ("06:00") a wake is sent whatever the queue.
	At []Clock
	// Location is At's time zone: time.Local when nil.
	Location *time.Location

	// State says how many articles wait and whether the embedder is
	// unavailable now.
	State func() (queued int, unavailable bool)
	Now   func() time.Time // time.Now when nil
	Logf  func(format string, args ...any)
}

// Clock is a time of day.
type Clock struct{ Hour, Minute int }

func (c Clock) String() string { return fmt.Sprintf("%02d:%02d", c.Hour, c.Minute) }

// ParseTimes reads "06:00,12:00,18:00".
func ParseTimes(s string) ([]Clock, error) {
	var out []Clock
	for f := range strings.SplitSeq(s, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		t, err := time.Parse("15:04", f)
		if err != nil {
			return nil, fmt.Errorf("wake time %q: want HH:MM", f)
		}
		out = append(out, Clock{t.Hour(), t.Minute()})
	}
	return out, nil
}

// Last is the last wake sent.
type Last struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	Result string    `json:"result"` // "ok", or what failed
}

// Waker wakes the embedding machine. Its methods are safe for concurrent use.
type Waker struct {
	o   Options
	mac net.HardwareAddr

	mu      sync.Mutex
	checked time.Time // the last Check: fixed times passed since are due
	last    Last
}

// New makes a Waker; it fails on a bad MAC or when there is no way to wake.
func New(o Options) (*Waker, error) {
	w := &Waker{o: o}
	if o.MAC == "" && o.URL == "" {
		return nil, errors.New("wake: set a MAC address or a URL")
	}
	if o.MAC != "" {
		mac, err := net.ParseMAC(o.MAC)
		if err != nil || len(mac) != 6 {
			return nil, fmt.Errorf("wake: MAC address %q: want six bytes, like 00:11:22:33:44:55", o.MAC)
		}
		w.mac = mac
	}
	if w.o.Broadcast == "" {
		w.o.Broadcast = DefaultBroadcast
	}
	if w.o.Client == nil {
		w.o.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if w.o.Queue <= 0 {
		w.o.Queue = 2000
	}
	if w.o.Every <= 0 {
		w.o.Every = 3 * time.Hour
	}
	if w.o.Location == nil {
		w.o.Location = time.Local
	}
	if w.o.Now == nil {
		w.o.Now = time.Now
	}
	if w.o.Logf == nil {
		w.o.Logf = log.Printf
	}
	return w, nil
}

// Run checks every minute whether to wake the machine, until ctx ends.
func (w *Waker) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		w.Check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Check wakes the machine if it is due, and returns why ("" when not).
func (w *Waker) Check(ctx context.Context) string {
	reason := w.due()
	if reason == "" {
		return ""
	}
	err := w.Wake(ctx)
	res := "ok"
	if err != nil {
		res = err.Error()
	}
	w.mu.Lock()
	w.last = Last{At: w.o.Now(), Reason: reason, Result: res}
	w.mu.Unlock()
	w.o.Logf("wake reason=%q result=%q", reason, res)
	return reason
}

// due says why a wake is due now, "" if none: a fixed time passed since the
// last check, or the queue over its threshold while the embedder is
// unavailable and no wake for Every.
func (w *Waker) due() string {
	now := w.o.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	prev := w.checked
	w.checked = now
	if !prev.IsZero() {
		for _, c := range w.o.At {
			if at := w.lastAt(c, now); at.After(prev) {
				return "at " + c.String()
			}
		}
	}
	if w.o.State == nil {
		return ""
	}
	n, down := w.o.State()
	if !down || n < w.o.Queue || (!w.last.At.IsZero() && now.Sub(w.last.At) < w.o.Every) {
		return ""
	}
	return fmt.Sprintf("queue %d", n)
}

// lastAt is the latest time of day c at or before now.
func (w *Waker) lastAt(c Clock, now time.Time) time.Time {
	n := now.In(w.o.Location)
	at := time.Date(n.Year(), n.Month(), n.Day(), c.Hour, c.Minute, 0, 0, w.o.Location)
	if at.After(n) {
		at = at.AddDate(0, 0, -1)
	}
	return at
}

// Last is the last wake sent; zero when none.
func (w *Waker) Last() Last {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last
}

// Wake sends the magic packet and posts to the hook, whichever are set.
func (w *Waker) Wake(ctx context.Context) error {
	var errs []error
	if w.mac != nil {
		if err := sendMagic(ctx, w.o.Broadcast, w.mac); err != nil {
			errs = append(errs, fmt.Errorf("wake-on-lan: %w", err))
		}
	}
	if w.o.URL != "" {
		if err := w.post(ctx); err != nil {
			errs = append(errs, fmt.Errorf("hook: %w", err))
		}
	}
	return errors.Join(errs...)
}

// MagicPacket is the Wake-on-LAN packet for mac: six 0xFF bytes, then the
// MAC sixteen times.
func MagicPacket(mac net.HardwareAddr) []byte {
	p := bytes.Repeat([]byte{0xFF}, 6)
	return append(p, slices.Repeat([]byte(mac), 16)...)
}

func sendMagic(ctx context.Context, addr string, mac net.HardwareAddr) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp4", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Write(MagicPacket(mac))
	return err
}

func (w *Waker) post(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.o.URL, strings.NewReader(`{"reason":"sismo"}`))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if w.o.Token != "" {
		req.Header.Set("Authorization", "Bearer "+w.o.Token)
	}
	resp, err := w.o.Client.Do(req)
	if ue := (*url.Error)(nil); errors.As(err, &ue) {
		return ue.Err // not the URL: a webhook's secret is often in it
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s", resp.Status)
	}
	return nil
}
