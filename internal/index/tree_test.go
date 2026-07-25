package index

import (
	"math/rand"
	"testing"
)

// unitSquareCCW produces a polygon (CCW) for a unit square
// centered at (cx, cy) with side length `side` in degrees.
func unitSquareCCW(id uint32, cx, cy, side float64) Polygon {
	half := side / 2
	return Polygon{
		ID: id,
		Lon: []float64{
			cx - half, cx + half, cx + half, cx - half,
		},
		Lat: []float64{
			cy - half, cy - half, cy + half, cy + half,
		},
	}
}

func TestBuild_Empty(t *testing.T) {
	t.Parallel()

	tr := Build(nil)
	if tr == nil {
		t.Fatal("Build(nil) returned nil")
	}
	if got, ok := tr.Lookup(0, 0); ok || got != 0 {
		t.Errorf("empty tree Lookup: got (%d, %v), want (0, false)", got, ok)
	}
}

func TestBuild_SinglePolygon(t *testing.T) {
	t.Parallel()

	// A square in central Moscow, ~10 km on a side.
	poly := unitSquareCCW(42, 37.6173, 55.7558, 0.1)
	tr := Build([]Polygon{poly})

	// Point well inside the square.
	id, ok := tr.Lookup(55.7558, 37.6173)
	if !ok || id != 42 {
		t.Errorf("inside Moscow square: got (%d, %v), want (42, true)", id, ok)
	}

	// Point well outside the square.
	if id, ok := tr.Lookup(0, 0); ok {
		t.Errorf("equator/prime meridian: got (%d, %v), want miss", id, ok)
	}
}

func TestBuild_RejectsDegenerate(t *testing.T) {
	t.Parallel()

	// 1-vertex polygon should be skipped, not crash.
	bad := Polygon{ID: 1, Lon: []float64{0}, Lat: []float64{0}}
	good := unitSquareCCW(7, 0, 0, 0.1)
	tr := Build([]Polygon{bad, good})

	if id, ok := tr.Lookup(0, 0); !ok || id != 7 {
		t.Errorf("good poly only: got (%d, %v), want (7, true)", id, ok)
	}
}

func TestBuild_MultiplePolygons(t *testing.T) {
	t.Parallel()

	// Three disjoint squares: Moscow, London, Tokyo.
	polys := []Polygon{
		unitSquareCCW(1, 37.6173, 55.7558, 1.0),  // Moscow
		unitSquareCCW(2, -0.1276, 51.5074, 1.0),  // London
		unitSquareCCW(3, 139.6917, 35.6895, 1.0), // Tokyo
	}
	tr := Build(polys)

	cases := []struct {
		lat, lon float64
		wantID   uint32
	}{
		{55.7558, 37.6173, 1},  // Moscow centre
		{51.5074, -0.1276, 2},  // London centre
		{35.6895, 139.6917, 3}, // Tokyo centre
		{0, 0, 0},              // Atlantic, no poly
		{55, 0, 0},             // North Sea, no poly
	}
	for _, c := range cases {
		id, ok := tr.Lookup(c.lat, c.lon)
		if c.wantID == 0 {
			if ok {
				t.Errorf("lat=%v lon=%v: expected miss, got id=%d", c.lat, c.lon, id)
			}
		} else {
			if !ok || id != c.wantID {
				t.Errorf("lat=%v lon=%v: got (%d, %v), want (%d, true)",
					c.lat, c.lon, id, ok, c.wantID)
			}
		}
	}
}

func TestBuild_OverlappingPolygons_FirstHitWins(t *testing.T) {
	t.Parallel()

	// Two concentric squares: smaller on top of bigger. Lookup
	// returns the first one PNPOLY accepts.
	outer := unitSquareCCW(1, 0, 0, 1.0) // 1° side
	inner := unitSquareCCW(2, 0, 0, 0.5) // 0.5° side
	tr := Build([]Polygon{outer, inner})

	id, ok := tr.Lookup(0, 0)
	if !ok {
		t.Fatal("centre: expected hit, got miss")
	}
	// We don't assert which one — first-hit is implementation-defined.
	if id != 1 && id != 2 {
		t.Errorf("centre: got id=%d, want 1 or 2", id)
	}
}

func TestBuild_TenThousandRandom(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skip in -short")
	}

	rng := rand.New(rand.NewSource(1))
	polys := make([]Polygon, 10_000)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.001 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	tr := Build(polys)

	// 1) Each polygon's centre must hit some polygon (possibly
	//    itself, possibly an overlapping one).
	misses := 0
	for i := 0; i < len(polys); i += 100 { // sample 1%
		p := polys[i]
		cx, cy := 0.0, 0.0
		for k := range p.Lon {
			cx += p.Lon[k]
			cy += p.Lat[k]
		}
		cx /= float64(len(p.Lon))
		cy /= float64(len(p.Lat))
		if _, ok := tr.Lookup(cy, cx); !ok {
			misses++
		}
	}
	if misses > 0 {
		t.Errorf("got %d misses out of %d samples", misses, len(polys)/100)
	}

	// 2) Random probes must not panic.
	for i := 0; i < 1_000; i++ {
		lat := rng.Float64()*160 - 80
		lon := rng.Float64()*360 - 180
		_, _ = tr.Lookup(lat, lon)
	}
}

func TestBuild_MultiplePolys_SameLeaf(t *testing.T) {
	t.Parallel()

	// Force several polygons to share a Hilbert cell so they end
	// up in the same leaf.
	polys := []Polygon{
		unitSquareCCW(1, 0, 0, 0.001),
		unitSquareCCW(2, 0.001, 0, 0.001),
		unitSquareCCW(3, 0, 0.001, 0.001),
	}
	tr := Build(polys)

	for _, c := range []struct {
		lat, lon float64
		wantID   uint32
	}{
		{0, 0, 1},
		{0, 0.001, 2},
		{0.001, 0, 3},
	} {
		id, ok := tr.Lookup(c.lat, c.lon)
		if !ok || id != c.wantID {
			t.Errorf("lat=%v lon=%v: got (%d, %v), want (%d, true)",
				c.lat, c.lon, id, ok, c.wantID)
		}
	}
}

// bruteForceLookup runs PNPOLY on every polygon directly,
// ignoring the tree. Used as a reference to validate Lookup
// against an independent search.
func bruteForceLookup(t *Tree, latDeg, lonDeg float64) (uint32, bool) {
	px := ProjectLon(lonDeg)
	py := ProjectLat(latDeg)
	for i := range t.polyOff {
		off := int(t.polyOff[i])
		count := int(t.polyVCount[i])
		if PNPOLY(px, py, t.vx, t.vy, off, count) {
			return t.polyID[i], true
		}
	}
	return 0, false
}

func TestLookup_MatchesBruteForce(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skip in -short")
	}

	rng := rand.New(rand.NewSource(7))
	polys := make([]Polygon, 1_000)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.001 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	tr := Build(polys)

	for i := 0; i < 500; i++ {
		lat := rng.Float64()*160 - 80
		lon := rng.Float64()*360 - 180
		idxID, idxOK := tr.Lookup(lat, lon)
		brID, brOK := bruteForceLookup(tr, lat, lon)
		// Both must agree on hit vs miss; the specific ID
		// may differ when polygons overlap (first-hit is
		// implementation-defined).
		if idxOK != brOK {
			t.Errorf("lat=%v lon=%v: hit/miss mismatch (idx=%d brute=%d)",
				lat, lon, idxID, brID)
		}
	}
}
