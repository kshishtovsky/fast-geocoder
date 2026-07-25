package geometry

import (
	"math/rand"
	"testing"
)

// Static fixtures - hoisted to package level so the benchmark loop
// only measures the operation under test, not the setup.
var (
	benchBBox = BoundingBox{Min: Point{Lat: 50, Lon: 30}, Max: Point{Lat: 60, Lon: 40}}

	benchInside = Point{Lat: 55.7558, Lon: 37.6173} // Moscow
	benchEdge   = Point{Lat: 50, Lon: 35}           // box south edge
	benchMiss   = Point{Lat: 0, Lon: 0}             // equator/prime meridian

	benchA = Point{Lat: 55.7558, Lon: 37.6173}
	benchB = Point{Lat: 59.9343, Lon: 30.3351}
)

// rng is a pre-seeded PRNG for randomised benchmarks.
var rng = rand.New(rand.NewSource(42))

func BenchmarkContains_Inside(b *testing.B) {
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = benchBBox.Contains(benchInside)
	}
	_ = sink
}

func BenchmarkContains_Edge(b *testing.B) {
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = benchBBox.Contains(benchEdge)
	}
	_ = sink
}

func BenchmarkContains_Miss(b *testing.B) {
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = benchBBox.Contains(benchMiss)
	}
	_ = sink
}

func BenchmarkContains_Random(b *testing.B) {
	// Build a random workload once.
	pts := make([]Point, 1024)
	for i := range pts {
		pts[i] = Point{
			Lat: -90 + rng.Float64()*180,
			Lon: -180 + rng.Float64()*360,
		}
	}

	var sink bool
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = benchBBox.Contains(pts[i&1023])
	}
	_ = sink
}

func BenchmarkDistance(b *testing.B) {
	var sink float64
	for i := 0; i < b.N; i++ {
		sink = Haversine(benchA, benchB)
	}
	_ = sink
}

func BenchmarkDistance_Random(b *testing.B) {
	pts := make([]Point, 1024)
	for i := range pts {
		pts[i] = Point{
			Lat: -90 + rng.Float64()*180,
			Lon: -180 + rng.Float64()*360,
		}
	}

	var sink float64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = Haversine(benchA, pts[i&1023])
	}
	_ = sink
}

// BenchmarkContains_Degenerate benchmarks the path-failure branch —
// important to know we don't regress on empty-box hot-path queries.
func BenchmarkContains_Degenerate(b *testing.B) {
	bbox := BoundingBox{Min: benchA, Max: benchA}
	var sink bool
	for i := 0; i < b.N; i++ {
		sink = bbox.Contains(benchB)
	}
	_ = sink
}
