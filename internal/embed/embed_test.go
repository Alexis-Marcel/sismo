package embed

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestVectorHelpers(t *testing.T) {
	v := Normalize([]float32{3, 4})
	if math.Abs(float64(v[0])-0.6) > 1e-6 || math.Abs(float64(v[1])-0.8) > 1e-6 {
		t.Fatalf("Normalize = %v", v)
	}
	if c := Cosine([]float32{1, 0}, []float32{0, 2}); c != 0 {
		t.Fatalf("orthogonal cosine = %v", c)
	}
	if c := Cosine([]float32{1, 1}, []float32{2, 2}); math.Abs(c-1) > 1e-9 {
		t.Fatalf("parallel cosine = %v", c)
	}
	if c := Cosine([]float32{1}, []float32{1, 2}); c != 0 {
		t.Fatalf("mismatched cosine = %v", c)
	}
	m := Mean([]float32{1, 0}, []float32{0, 1})
	if math.Abs(float64(m[0])-math.Sqrt2/2) > 1e-6 || m[0] != m[1] {
		t.Fatalf("Mean = %v", m)
	}
	if Mean() != nil {
		t.Fatal("Mean of nothing is not nil")
	}
}

func TestHash(t *testing.T) {
	e := NewHash(256)
	vs, err := e.Embed(context.Background(), []string{
		"Strong earthquake hits off Japan's coast",
		"Strong earthquake strikes off the coast of Japan",
		"Apple unveils new iPhone",
		"Strong earthquake hits off Japan's coast",
	})
	if err != nil {
		t.Fatal(err)
	}
	same, other := Cosine(vs[0], vs[1]), Cosine(vs[0], vs[2])
	t.Logf("paraphrase %.3f unrelated %.3f", same, other)
	if same <= other+0.3 {
		t.Fatalf("paraphrase %.2f not well above unrelated %.2f", same, other)
	}
	if c := Cosine(vs[0], vs[3]); math.Abs(c-1) > 1e-6 {
		t.Fatalf("not deterministic: %v", c)
	}
	if len(vs[0]) != 256 || e.Name() != "hash:256" {
		t.Fatalf("dim %d name %q", len(vs[0]), e.Name())
	}
}

func TestHTTP(t *testing.T) {
	var calls, fails atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("path %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if fails.Add(1) == 1 { // first request: rate limited
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "m" {
			t.Errorf("decode %v model %q", err, req.Model)
		}
		var resp response
		resp.Data = make([]struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}, len(req.Input))
		for i := range req.Input { // answer out of order, unnormalised
			j := len(req.Input) - 1 - i
			resp.Data[i].Index = j
			resp.Data[i].Embedding = []float32{float32(len(req.Input[j])), 0}
			if req.Input[j][:3] != "q: " {
				t.Errorf("no prefix: %q", req.Input[j])
			}
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	e := NewHTTP(srv.URL+"/", "m", "k", nil, WithPrefix("q: "), WithRetries(2, time.Millisecond))
	texts := make([]string, 70)
	for i := range texts {
		texts[i] = string(make([]byte, i%5+1))
	}
	vs, err := e.Embed(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 70 || calls.Load() != 3 { // 429, batch of 64, batch of 6
		t.Fatalf("%d vectors in %d calls", len(vs), calls.Load())
	}
	for _, v := range vs {
		if v[0] != 1 {
			t.Fatalf("not normalised: %v", v)
		}
	}
	if e.Name() != "http:m" {
		t.Fatal(e.Name())
	}
}

func TestHTTPFinalError(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "no such model", http.StatusNotFound)
	}))
	defer srv.Close()
	_, err := NewHTTP(srv.URL, "m", "", nil, WithRetries(3, time.Millisecond)).Embed(context.Background(), []string{"x"})
	if err == nil || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
}
