package source

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCheckRedirect(t *testing.T) {
	old := lookupHost
	defer func() { lookupHost = old }()
	lookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "news.example.org":
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		case "nas.example.org":
			return []netip.Addr{netip.MustParseAddr("192.168.1.20")}, nil
		}
		return nil, errors.New("no such host")
	}
	req := func(u string) *http.Request {
		r, _ := http.NewRequest(http.MethodGet, u, nil)
		return r
	}
	public := []*http.Request{req("https://news.example.org/feed")}
	for _, tc := range []struct {
		to   string
		via  []*http.Request
		fail bool
	}{
		{"https://news.example.org/other", public, false},
		{"http://127.0.0.1:8080/admin", public, true},
		{"http://localhost/", public, true},
		{"http://169.254.169.254/latest/meta-data", public, true},
		{"http://[::1]/", public, true},
		{"http://10.0.0.1/", public, true},
		{"http://nas.example.org/", public, true},
		{"http://100.64.0.1/", public, true},
		// A feed on the LAN may move within the LAN: the operator chose it.
		{"http://192.168.1.21/feed", []*http.Request{req("http://nas.example.org/feed")}, false},
		{"ftp://news.example.org/x", public, true},
		{"https://news.example.org/6", []*http.Request{public[0], public[0], public[0], public[0], public[0]}, true},
	} {
		err := checkRedirect(req(tc.to), tc.via)
		if (err != nil) != tc.fail {
			t.Errorf("redirect to %s: err %v, want failure %v", tc.to, err, tc.fail)
		}
	}
}

func TestClientRefusesRedirectToLoopback(t *testing.T) {
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("secret")) }))
	defer inner.Close()
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inner.URL, http.StatusFound)
	}))
	defer outer.Close()
	old := lookupHost
	defer func() { lookupHost = old }()
	lookupHost = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	// news.example.org stands for a public server: dial the outer one for it.
	outerAddr := strings.TrimPrefix(outer.URL, "http://")
	tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "news.example.org:") {
			addr = outerAddr
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	c := newClient(&http.Client{Transport: tr, Timeout: 5 * time.Second}, "test")
	_, port, _ := net.SplitHostPort(outerAddr)
	body, err := c.get(context.Background(), "http://news.example.org:"+port+"/feed", false)
	if !errors.Is(err, errPrivateRedirect) {
		t.Fatalf("got %q, %v; want the redirect refused", body, err)
	}
}

func TestParseGKGZipBomb(t *testing.T) {
	old := gkgMaxCSV
	defer func() { gkgMaxCSV = old }()
	gkgMaxCSV = 4 << 20
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("bomb.csv")
	if err != nil {
		t.Fatal(err)
	}
	line := bytes.Repeat([]byte("a"), 1<<20)
	line = append(line, '\n')
	for i := int64(0); i < gkgMaxCSV>>20+2; i++ {
		w.Write(line)
	}
	zw.Close()
	if buf.Len() > 4<<20 {
		t.Fatalf("the fixture zip weighs %d bytes", buf.Len())
	}
	if _, err := parseGKGZip(buf.Bytes(), false, time.Now()); err == nil {
		t.Fatal("a zip inflating past the cap was read")
	}
}

func TestCapReader(t *testing.T) {
	// The zip header may lie about the size: the reader counts for real.
	r := &capReader{r: bytes.NewReader(make([]byte, 100)), left: 99}
	if _, err := io.ReadAll(r); !errors.Is(err, errTooBig) {
		t.Errorf("100 bytes past a cap of 99: %v", err)
	}
	r = &capReader{r: bytes.NewReader(make([]byte, 99)), left: 99}
	if b, err := io.ReadAll(r); err != nil || len(b) != 99 {
		t.Errorf("99 bytes under a cap of 99: %d, %v", len(b), err)
	}
}

func TestCleanTitle(t *testing.T) {
	long := strings.Repeat("word ", 1000)
	if got := []rune(cleanTitle(long)); len(got) > titleLen+1 {
		t.Errorf("title of %d runes kept", len(got))
	}
	if got := cleanTitle("Breaking\x00\x1b[31m news\n\tnow"); got != "Breaking [31m news now" {
		t.Errorf("cleanTitle = %q", got)
	}
}
