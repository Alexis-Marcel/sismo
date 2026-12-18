package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	a, _ := st.AddArticles(ctx, []model.Article{{URL: "https://example.org/1", Title: "Rail strike", Summary: "SECRET SUMMARY", Source: "example.org", Country: "FR", Published: now, Fetched: now}})
	st.Assign(ctx, a[0].ID, e.ID)

	h := Handler(Options{Store: st, Token: "tok", Public: true})
	r := reqBody(http.MethodPut, "/api/profiles/sam", `{"country":"fr","neighbors":true,"interests":["maths"," tech "]}`)
	if w := doReq(h, r, "tok"); w.Code != 200 || !strings.Contains(w.Body.String(), `"FR"`) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if w := doReq(h, reqBody(http.MethodPut, "/api/profiles/sam", `{}`), ""); w.Code != http.StatusForbidden {
		t.Fatalf("put without token: %d", w.Code)
	}
	if w := doReq(h, reqBody("GET", "/api/brief?profile=sam", ""), ""); w.Code != http.StatusForbidden {
		t.Fatalf("public brief of a profile: %d", w.Code)
	}
	w := doReq(h, reqBody("GET", "/api/brief?country=FR&interests=maths,tech&per=3", ""), "")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `"key":"country"`) || !strings.Contains(body, `"local_sources":1`) ||
		!strings.Contains(body, `"key":"interest:tech"`) || strings.Contains(body, "SECRET") {
		t.Fatalf("public brief: %d %s", w.Code, body)
	}
	if w := doReq(h, reqBody("GET", "/api/brief?profile=sam", ""), "tok"); w.Code != 200 || !strings.Contains(w.Body.String(), `"profile":"sam"`) {
		t.Fatalf("brief of a profile: %d %s", w.Code, w.Body)
	}
	if w := doReq(h, reqBody("GET", "/api/profiles", ""), "tok"); !strings.Contains(w.Body.String(), `"interests":["maths","tech"]`) {
		t.Fatalf("profiles: %s", w.Body)
	}
	if w := doReq(h, reqBody("DELETE", "/api/profiles/sam", ""), "tok"); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := doReq(h, reqBody("GET", "/api/brief?profile=sam", ""), "tok"); w.Code != http.StatusNotFound {
		t.Fatalf("deleted profile: %d", w.Code)
	}
}

func reqBody(method, path, body string) *http.Request {
	r, _ := http.NewRequest(method, "http://example.org"+path, strings.NewReader(body))
	return r
}

func doReq(h http.Handler, r *http.Request, token string) *httptest.ResponseRecorder {
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
