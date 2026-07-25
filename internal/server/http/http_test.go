package httpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kshishtovsky/fast-geocoder/internal/index"
)

// makeServer constructs a Server backed by a small in-memory
// tree. We build the tree, write it to a temp .bin, then
// LoadMmap it so the tests exercise the same code path the
// production server uses.
func makeServer(t *testing.T) *Server {
	t.Helper()

	polys := []index.Polygon{
		{ID: 1, Lon: []float64{37, 38, 38, 37}, Lat: []float64{55, 55, 56, 56}},       // Russia
		{ID: 2, Lon: []float64{-0.5, 0.5, 0.5, -0.5}, Lat: []float64{51, 51, 52, 52}}, // London
		{ID: 3, Lon: []float64{139, 140, 140, 139}, Lat: []float64{35, 35, 36, 36}},   // Tokyo
	}
	tr := index.Build(polys)
	tmp := filepath.Join(t.TempDir(), "test.bin")
	if err := tr.Save(tmp); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := index.LoadMmap(tmp)
	if err != nil {
		t.Fatalf("LoadMmap: %v", err)
	}
	t.Cleanup(func() { _ = loaded.Close() })
	return NewServer(loaded)
}

func TestServer_LookupHit(t *testing.T) {
	t.Parallel()
	srv := makeServer(t)

	// Moscow.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/lookup?lat=55.5&lon=37.5", nil)
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type: got %q", got)
	}

	var body response
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Found {
		t.Errorf("Found: got false, want true")
	}
	if body.PolygonID != 1 {
		t.Errorf("PolygonID: got %d, want 1", body.PolygonID)
	}
	if body.LatencyNS <= 0 {
		t.Errorf("LatencyNS: got %d, want > 0", body.LatencyNS)
	}
}

func TestServer_LookupMiss(t *testing.T) {
	t.Parallel()
	srv := makeServer(t)

	// Atlantic.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/lookup?lat=0&lon=0", nil)
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200", rec.Code)
	}

	var body response
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Found {
		t.Errorf("Found: got true, want false")
	}
	if body.PolygonID != 0 {
		t.Errorf("PolygonID: got %d, want 0", body.PolygonID)
	}
}

func TestServer_BadRequest(t *testing.T) {
	t.Parallel()
	srv := makeServer(t)

	cases := []struct {
		name   string
		method string
		url    string
		want   int
	}{
		{"missing both", http.MethodGet, "/lookup", http.StatusBadRequest},
		{"missing lon", http.MethodGet, "/lookup?lat=1", http.StatusBadRequest},
		{"missing lat", http.MethodGet, "/lookup?lon=1", http.StatusBadRequest},
		{"bad lat", http.MethodGet, "/lookup?lat=abc&lon=1", http.StatusBadRequest},
		{"bad lon", http.MethodGet, "/lookup?lat=1&lon=abc", http.StatusBadRequest},
		{"POST rejected", http.MethodPost, "/lookup?lat=1&lon=2", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(c.method, c.url, nil)
			srv.Routes().ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("status: got %d, want %d", rec.Code, c.want)
			}
		})
	}
}

func TestServer_Healthz(t *testing.T) {
	t.Parallel()
	srv := makeServer(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	srv.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200", rec.Code)
	}
	body, _ := io.ReadAll(rec.Body)
	if string(body) != "ok" {
		t.Errorf("body: got %q, want %q", body, "ok")
	}
}

func TestServer_RequestCount(t *testing.T) {
	t.Parallel()
	srv := makeServer(t)

	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/lookup?lat=55.5&lon=37.5", nil)
		srv.Routes().ServeHTTP(rec, req)
	}
	if got := srv.RequestCount(); got != 5 {
		t.Errorf("RequestCount: got %d, want 5", got)
	}
}
