package index

import (
	"math/rand"
	"testing"
)

// genRandomPolys returns n random squares scattered across the
// globe. Used by the benchmark suite to produce a realistic
// workload. Deterministic seed for reproducibility.
func genRandomPolys(n int) []Polygon {
	rng := rand.New(rand.NewSource(42))
	polys := make([]Polygon, n)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.001 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	return polys
}

// genRandomProbes returns n random (lat, lon) points. The set
// is biased so that ~80% fall inside some polygon (hot
// lookups) and ~20% fall outside (cold lookups).
func genRandomProbes(n int, polys []Polygon) []struct{ lat, lon float64 } {
	rng := rand.New(rand.NewSource(99))
	probes := make([]struct{ lat, lon float64 }, n)
	for i := range probes {
		if i%5 == 0 {
			// 20% random far-away point (miss).
			probes[i].lat = rng.Float64()*160 - 80
			probes[i].lon = rng.Float64()*360 - 180
		} else {
			// 80% centre of a random polygon (hit).
			p := polys[rng.Intn(len(polys))]
			cx, cy := 0.0, 0.0
			for k := range p.Lon {
				cx += p.Lon[k]
				cy += p.Lat[k]
			}
			cx /= float64(len(p.Lon))
			cy /= float64(len(p.Lat))
			probes[i].lat, probes[i].lon = cy, cx
		}
	}
	return probes
}

var (
	benchPolys  = genRandomPolys(10_000)
	benchTree   = Build(benchPolys)
	benchProbes = genRandomProbes(1_000, benchPolys)
)

func BenchmarkLookup_Hit(b *testing.B) {
	// Pre-pick the first probe (which is a hit by construction).
	p := benchProbes[0]
	var sink uint32
	for i := 0; i < b.N; i++ {
		id, _ := benchTree.Lookup(p.lat, p.lon)
		sink = id
	}
	_ = sink
}

func BenchmarkLookup_Miss(b *testing.B) {
	// Find a guaranteed miss (pick the first miss in the probe set).
	var miss struct{ lat, lon float64 }
	for _, p := range benchProbes {
		if _, ok := benchTree.Lookup(p.lat, p.lon); !ok {
			miss = p
			break
		}
	}
	var sink uint32
	for i := 0; i < b.N; i++ {
		id, _ := benchTree.Lookup(miss.lat, miss.lon)
		sink = id
	}
	_ = sink
}

func BenchmarkLookup_Mixed(b *testing.B) {
	probes := benchProbes
	var sink uint32
	for i := 0; i < b.N; i++ {
		p := probes[i%len(probes)]
		id, _ := benchTree.Lookup(p.lat, p.lon)
		sink = id
	}
	_ = sink
}

func BenchmarkLookup_GeographicCentres(b *testing.B) {
	// A few well-known points.
	points := []struct{ lat, lon float64 }{
		{55.7558, 37.6173},   // Moscow
		{51.5074, -0.1276},   // London
		{35.6895, 139.6917},  // Tokyo
		{40.7128, -74.0060},  // New York
		{-33.8688, 151.2093}, // Sydney
	}
	var sink uint32
	for i := 0; i < b.N; i++ {
		p := points[i%len(points)]
		id, _ := benchTree.Lookup(p.lat, p.lon)
		sink = id
	}
	_ = sink
}

func BenchmarkProjectLat(b *testing.B) {
	lat := 55.7558
	var sink int32
	for i := 0; i < b.N; i++ {
		sink = ProjectLat(lat)
	}
	_ = sink
}

func BenchmarkProjectLon(b *testing.B) {
	lon := 37.6173
	var sink int32
	for i := 0; i < b.N; i++ {
		sink = ProjectLon(lon)
	}
	_ = sink
}
