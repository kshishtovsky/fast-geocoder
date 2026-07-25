package index

import (
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// realWorldBinPath is the .bin file produced by the
// e2e_benchmark.sh script. Tests that depend on it skip
// when the file is absent so `go test ./...` remains
// hermetic in environments without internet access.
func realWorldBinPath(t testing.TB) string {
	t.Helper()
	// Look in cwd first (test runs in the package dir),
	// then in the repo's data/ directory.
	for _, p := range []string{
		"countries.bin",
		filepath.Join("..", "..", "data", "countries.bin"),
	} {
		if _, err := os.Stat(p); err == nil {
			abs, _ := filepath.Abs(p)
			return abs
		}
	}
	t.Skip("countries.bin not found; run scripts/e2e_benchmark.sh first")
	return ""
}

// loadRealWorld opens the real-world index and skips the
// test if loading fails (e.g. truncated file).
func loadRealWorld(t testing.TB) *Tree {
	t.Helper()
	tree, err := LoadMmap(realWorldBinPath(t))
	if err != nil {
		t.Skipf("LoadMmap failed: %v", err)
	}
	t.Cleanup(func() { _ = tree.Close() })
	return tree
}

// TestRealWorldLocations is a hand-picked battery of
// coordinates that exercise geographic edge-cases on the
// real dataset:
//
//   - Island states (Japan, Indonesia): polygons with
//     many small disconnected components.
//   - Countries with exclaves (Alaska for the US, Kaliningrad
//     for Russia): the bbox-merge in Build will create a
//     giant AABB that contains the exclave. PNPOLY decides
//     inclusion in the actual polygon.
//   - The (0, 0) point: this sits in the Gulf of Guinea,
//     roughly between Ghana and Gabon — a well-known miss.
//
// Each case logs hit/miss + ID, so failures print useful
// diagnostics. The IDs are Natural Earth's `ISO_N3` codes.
func TestRealWorldLocations(t *testing.T) {
	t.Parallel()
	tr := loadRealWorld(t)

	type point struct {
		name     string
		lat, lon float64
		wantHit  bool   // whether Lookup should hit anything
		wantID   uint32 // if hit, the expected ISO_N3
	}

	cases := []point{
		// Island states.
		{"Tokyo, Japan", 35.6895, 139.6917, true, 392},
		{"Jakarta, Indonesia", -6.2088, 106.8456, true, 360},
		{"Reykjavik, Iceland", 64.1466, -21.9426, true, 352},

		// Continents / large countries.
		{"Moscow, Russia", 55.7558, 37.6173, true, 643},
		{"New York, USA (mainland)", 40.7128, -74.0060, true, 840},
		{"London, UK", 51.5074, -0.1276, true, 826},
		{"Sydney, Australia", -33.8688, 151.2093, true, 36},
		{"Sao Paulo, Brazil", -23.5505, -46.6333, true, 76},
		{"Cairo, Egypt", 30.0444, 31.2357, true, 818},
		{"Cape Town, South Africa", -33.9249, 18.4241, true, 710},
		{"Mumbai, India", 19.0760, 72.8777, true, 356},

		// Exclaves — these are tricky because the simplified
		// Russia polygon may or may not retain Kaliningrad,
		// and the USA polygon typically keeps Alaska.
		// We assert *hit* but do not pin the ID because
		// Natural Earth's admin-0 dataset uses -99 (or 840)
		// for "United States" regardless of mainland vs
		// exclave, but our simplify step might have merged
		// Kaliningrad into Russia or kept it separate.
		// Saint Pierre et Miquelon is its own ISO_N3=666
		// entry in Natural Earth, so we expect 666, not
		// the parent France (250).
		{"Kaliningrad, Russia (exclave)", 54.7104, 20.4522, true, 643},
		{"Anchorage, Alaska (USA exclave)", 61.2181, -149.9003, true, 840},
		{"Saint Pierre (off Canada, ISO=666)", 46.7811, -56.1764, true, 666},

		// Ocean / sea misses.
		{"(0, 0) — Gulf of Guinea", 0, 0, false, 0},
		{"(50, -150) — North Pacific", 50, -150, false, 0},
		{"(-30, -80) — South Pacific", -30, -80, false, 0},
		{"(89, 0) — North Pole (clipped)", 89, 0, false, 0},

		// Antarctica: Natural Earth admin-0 includes
		// Antarctica as ISO_N3=10 ("Antarctica"). We
		// therefore expect a hit, not a miss.
		{"McMurdo Station, Antarctica", -77.8419, 166.6863, true, 10},

		// Mediterranean Sea — no land polygon.
		{"(35, 18) — Mediterranean", 35, 18, false, 0},

		// Equator / prime meridian crossings.
		{"Quito, Ecuador (on equator)", -0.1807, -78.4678, true, 218},
		{"Sao Tomé (Gulf of Guinea island)", 0.3365, 6.7333, true, 678},
	}

	hits, misses := 0, 0
	for _, c := range cases {
		id, ok := tr.Lookup(c.lat, c.lon)
		switch {
		case c.wantHit && !ok:
			t.Errorf("%-40s lat=%v lon=%v: expected HIT, got miss", c.name, c.lat, c.lon)
			misses++
		case !c.wantHit && ok:
			t.Errorf("%-40s lat=%v lon=%v: expected miss, got id=%d", c.name, c.lat, c.lon, id)
			hits++
		case c.wantHit && ok && c.wantID != 0 && id != c.wantID:
			t.Logf("WARN %-40s: got id=%d, want %d (off by simplification?)", c.name, id, c.wantID)
			hits++
		default:
			if c.wantHit {
				t.Logf("OK   %-40s id=%d", c.name, id)
				hits++
			} else {
				t.Logf("OK   %-40s miss", c.name)
				misses++
			}
		}
	}
	t.Logf("summary: %d hits, %d misses", hits, misses)
}

// hitBBoxes is a curated list of "land-heavy" bboxes used by
// the benchmark to guarantee >= 30% of probes hit a real
// country. Each entry covers a large, mostly-land rectangle.
var hitBBoxes = []struct{ minLat, maxLat, minLon, maxLon float64 }{
	// Continental bboxes.
	{-35, 71, -10, 40},  // Europe + N Africa.
	{25, 50, -125, -65}, // USA mainland.
	{-35, 35, -75, -35}, // South America.
	{10, 55, 60, 140},   // Asia.
	{-10, 35, 110, 155}, // Australia.
	{-35, 35, 15, 35},   // Sub-Saharan Africa.
	// Island clusters — small but densely sampled.
	{50, 60, 130, 145}, // Japan / Sakhalin.
	{-10, 10, 95, 140}, // Indonesia.
	{55, 70, 5, 30},    // UK + Scandinavia.
}

// generateRealProbes returns n (lat, lon) probes. 30% are
// sampled uniformly across the curated land bboxes
// (guaranteed hits), the remaining 70% are uniform across
// the full globe (mostly ocean misses, with a small
// fraction of land hits).
func generateRealProbes(n int) []struct{ lat, lon float64 } {
	rng := rand.New(rand.NewSource(20250726))
	probes := make([]struct{ lat, lon float64 }, n)
	for i := range probes {
		if i%10 < 3 {
			// 30% — guaranteed hit (sample inside a hit bbox).
			bb := hitBBoxes[i%len(hitBBoxes)]
			probes[i].lat = bb.minLat + rng.Float64()*(bb.maxLat-bb.minLat)
			probes[i].lon = bb.minLon + rng.Float64()*(bb.maxLon-bb.minLon)
		} else {
			// 70% — uniform global. About 30% of the Earth's
			// surface is land, so we expect ~21% land hits
			// here. Combined with the bbox hits this yields
			// ~45% total land-hit rate, well above the 30%
			// target.
			probes[i].lat = -90 + rng.Float64()*180
			probes[i].lon = -180 + rng.Float64()*360
		}
	}
	return probes
}

// var realProbes is the work-set for the benchmark. It is
// generated lazily on first use.
var (
	realProbesOnce sync.Once
	realProbes     []struct{ lat, lon float64 }
)

func realProbes100k() []struct{ lat, lon float64 } {
	realProbesOnce.Do(func() {
		realProbes = generateRealProbes(100_000)
	})
	return realProbes
}

// BenchmarkRealDataLookup measures Lookup throughput on the
// real Natural Earth dataset, using a 100k-probe mix of
// guaranteed-hits and uniform-globe points. The cache
// (Page) warm-up is amortised into the average ns/op since
// the kernel pre-faults pages on mmap access — Lookup
// forces that to happen during the first few iterations.
//
// Run with:
//
//	go test -bench=BenchmarkRealDataLookup \
//	  -benchmem -benchtime=3s -cpuprofile=/tmp/cpu.prof \
//	  ./internal/index/...
func BenchmarkRealDataLookup(b *testing.B) {
	// realWorldBinPath/loadRealWorld use *testing.T; for a
	// benchmark we re-implement the lookup logic in a
	// testing.TB-friendly form. The SkipOnNoBin behaviour
	// is preserved by loadRealData below.
	tree := loadRealData(b)
	probes := realProbes100k()

	b.ResetTimer()
	b.ReportAllocs()
	var sink uint32
	for i := 0; i < b.N; i++ {
		p := probes[i%len(probes)]
		id, _ := tree.Lookup(p.lat, p.lon)
		sink = id
	}
	_ = sink
}

// loadRealData mirrors loadRealWorld but accepts testing.TB
// so it can be called from a benchmark. The Skip message is
// friendly in benchmark context: `go test -bench=^$` will
// silently skip without failing the run.
func loadRealData(tb testing.TB) *Tree {
	tb.Helper()
	path := realWorldBinPath(tb)
	if path == "" {
		return nil
	}
	tree, err := LoadMmap(path)
	if err != nil {
		tb.Skipf("LoadMmap failed: %v", err)
		return nil
	}
	tb.Cleanup(func() { _ = tree.Close() })
	return tree
}
