package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

const payload = `<img src=x onerror=alert(1)>`

// hostileStore serves one event whose title and headline are HTML.
type hostileStore struct{ model.Store }

func (hostileStore) Events(context.Context, model.EventQuery) ([]model.Event, error) {
	return []model.Event{{ID: 1, Title: payload, Topic: "other"}}, nil
}

func (hostileStore) Event(context.Context, int64) (model.Event, []model.Article, error) {
	return model.Event{ID: 1, Title: payload, Articles: 1, LastSeen: now}, []model.Article{
		{Title: payload, URL: "javascript:alert(1)", Source: payload, Published: now},
	}, nil
}

// TestHostileTitleServedAsJSON checks that an outlet's HTML reaches the page
// only as JSON the browser will not sniff, under the page's CSP; the page's
// script then shows it as text (checked in a browser, see app.js el()).
func TestHostileTitleServedAsJSON(t *testing.T) {
	ts := httptest.NewServer(Handler(Options{Store: hostileStore{}, Now: func() time.Time { return now }}))
	defer ts.Close()
	for _, path := range []string{"/api/events", "/api/event/1"} {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s: Content-Type %q", path, ct)
		}
		if res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", path)
		}
		if res.Header.Get("Content-Security-Policy") != CSP {
			t.Errorf("%s: no CSP", path)
		}
		// encoding/json escapes < and > so the title cannot open a tag even
		// if the body were ever read as HTML
		if strings.Contains(string(body), "<img") || !strings.Contains(string(body), `\u003cimg src=x onerror=alert(1)\u003e`) {
			t.Errorf("%s: title not escaped in %s", path, body)
		}
	}
}

// TestPageCSP checks the page itself carries a CSP without inline code.
func TestPageCSP(t *testing.T) {
	ts := httptest.NewServer(Handler(Options{Store: hostileStore{}, Now: func() time.Time { return now }}))
	defer ts.Close()
	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	csp := res.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP allows inline code: %q", csp)
	}
	// no inline script or handler in the page: the CSP would block it
	if s := string(body); strings.Contains(s, "<script>") || strings.Contains(s, " onclick=") || strings.Contains(s, " style=") {
		t.Error("index.html has inline script or style")
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("page without nosniff")
	}
}
