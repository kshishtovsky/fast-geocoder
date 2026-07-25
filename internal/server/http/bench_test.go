package httpserver

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kshishtovsky/fast-geocoder/internal/index"
)

// BenchmarkHTTPServer measures the full HTTP/JSON roundtrip
// for a hit (the "happy path") and a miss. The handler is
// driven via the public ServeHTTP path with a pre-built
// httptest.ResponseRecorder — this exercises the same code
// as a real socket (URL parsing, handler dispatch, JSON
// encode) but skips the kernel's TCP loopback overhead.
//
// Use these numbers to compare with the in-process
// BenchmarkLookup (which is the engine cost alone).
func BenchmarkHTTPServer(b *testing.B) {
	b.Run("synthetic", func(b *testing.B) {
		polys := makeBenchPolys(b)
		tr := index.Build(polys)
		tmp := filepath.Join(b.TempDir(), "bench.bin")
		if err := tr.Save(tmp); err != nil {
			b.Fatal(err)
		}
		loaded, err := index.LoadMmap(tmp)
		if err != nil {
			b.Fatal(err)
		}
		defer func() { _ = loaded.Close() }()
		runHTTPBench(b, NewServer(loaded))
	})

	// Real-world dataset: Natural Earth admin-0.
	// This is the comparison baseline: the engine's
	// BenchmarkRealDataLookup is 9 170 ns/op on this
	// file. The HTTP handler adds URL parsing, JSON
	// encoding and httptest machinery on top.
	b.Run("natural_earth", func(b *testing.B) {
		const path = "../../../data/countries.bin"
		loaded, err := index.LoadMmap(path)
		if err != nil {
			b.Skipf("data/countries.bin not found: %v", err)
		}
		defer func() { _ = loaded.Close() }()
		runHTTPBench(b, NewServer(loaded))
	})
}

func runHTTPBench(b *testing.B, srv *Server) {
	b.Helper()
	mux := srv.Routes()

	hitReq := httptest.NewRequest(http.MethodGet, "/lookup?lat=55.5&lon=37.5", nil)
	missReq := httptest.NewRequest(http.MethodGet, "/lookup?lat=0&lon=0", nil)

	b.Run("hit", func(b *testing.B) {
		b.ReportAllocs()
		rec := httptest.NewRecorder()
		for i := 0; i < b.N; i++ {
			mux.ServeHTTP(rec, hitReq)
		}
	})
	b.Run("miss", func(b *testing.B) {
		b.ReportAllocs()
		rec := httptest.NewRecorder()
		for i := 0; i < b.N; i++ {
			mux.ServeHTTP(rec, missReq)
		}
	})
}

// makeBenchPolys generates 1 000 random polygons spread
// across the world. The "Moscow" hit test always lands
// inside the first polygon (centered near 55, 37).
func makeBenchPolys(b *testing.B) []index.Polygon {
	b.Helper()
	// Pseudo-random but deterministic for stable bench
	// numbers; we don't need the math/rand state here.
	out := make([]index.Polygon, 1000)
	for i := range out {
		cx := -180.0 + float64(i%360)*1.0
		cy := -80.0 + float64(i/5)*0.4
		if i == 0 {
			// Force the first polygon to contain Moscow.
			cx, cy = 37.5, 55.5
		}
		out[i] = index.Polygon{
			ID:  uint32(i + 1),
			Lon: []float64{cx - 0.25, cx + 0.25, cx + 0.25, cx - 0.25},
			Lat: []float64{cy - 0.25, cy - 0.25, cy + 0.25, cy + 0.25},
		}
	}
	return out
}
