package geometry

import (
	"math"
	"testing"
)

const eps = 1e-9

func TestPoint_ValueType(t *testing.T) {
	t.Parallel()

	p := Point{Lat: 10, Lon: 20}
	if got := p.Lat; got != 10 {
		t.Fatalf("Lat: got %v, want 10", got)
	}
	if got := p.Lon; got != 20 {
		t.Fatalf("Lon: got %v, want 20", got)
	}
}

func TestBoundingBox_Contains_Inside(t *testing.T) {
	t.Parallel()

	b := BoundingBox{Min: Point{Lat: 0, Lon: 0}, Max: Point{Lat: 10, Lon: 10}}
	p := Point{Lat: 5, Lon: 5}

	if !b.Contains(p) {
		t.Fatal("expected inner point to be contained")
	}
}

func TestBoundingBox_Contains_Outside(t *testing.T) {
	t.Parallel()

	b := BoundingBox{Min: Point{Lat: 0, Lon: 0}, Max: Point{Lat: 10, Lon: 10}}

	cases := []struct {
		name string
		p    Point
	}{
		{"north", Point{Lat: 11, Lon: 5}},
		{"south", Point{Lat: -1, Lon: 5}},
		{"east", Point{Lat: 5, Lon: 11}},
		{"west", Point{Lat: 5, Lon: -1}},
		{"north-east corner", Point{Lat: 10.0001, Lon: 10.0001}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if b.Contains(tc.p) {
				t.Fatalf("point %+v must not be contained", tc.p)
			}
		})
	}
}

func TestBoundingBox_Contains_Boundary(t *testing.T) {
	t.Parallel()

	b := BoundingBox{Min: Point{Lat: 0, Lon: 0}, Max: Point{Lat: 10, Lon: 10}}

	// Boundary points must be considered contained (closed interval).
	boundary := []Point{
		{Lat: 0, Lon: 0},
		{Lat: 0, Lon: 10},
		{Lat: 10, Lon: 0},
		{Lat: 10, Lon: 10},
		{Lat: 0, Lon: 5},
		{Lat: 5, Lon: 0},
		{Lat: 10, Lon: 5},
		{Lat: 5, Lon: 10},
	}

	for _, p := range boundary {
		if !b.Contains(p) {
			t.Errorf("boundary point %+v must be contained", p)
		}
	}
}

func TestBoundingBox_Contains_NegativeCoords(t *testing.T) {
	t.Parallel()

	b := BoundingBox{Min: Point{Lat: -10, Lon: -20}, Max: Point{Lat: -5, Lon: -15}}

	if !b.Contains(Point{Lat: -7, Lon: -17}) {
		t.Fatal("inner negative-coord point must be contained")
	}
	if b.Contains(Point{Lat: -11, Lon: -17}) {
		t.Fatal("lat below Min must not be contained")
	}
	if b.Contains(Point{Lat: -7, Lon: -21}) {
		t.Fatal("lon below Min must not be contained")
	}
}

func TestBoundingBox_Contains_EquatorCrossing(t *testing.T) {
	t.Parallel()

	// Box crosses the equator and the prime meridian.
	b := BoundingBox{Min: Point{Lat: -5, Lon: -5}, Max: Point{Lat: 5, Lon: 5}}

	cases := []Point{
		{Lat: 0, Lon: 0}, // origin
		{Lat: 0.0001, Lon: 0},
		{Lat: 0, Lon: -0.0001},
		{Lat: -3.5, Lon: 4.5},
	}

	for _, p := range cases {
		if !b.Contains(p) {
			t.Errorf("equator-crossing point %+v must be contained", p)
		}
	}
}

func TestBoundingBox_Contains_Singleton(t *testing.T) {
	t.Parallel()

	// Degenerate box [p,p] contains exactly the point p.
	p := Point{Lat: 42.5, Lon: 13.5}
	b := BoundingBox{Min: p, Max: p}

	if !b.Contains(p) {
		t.Fatal("singleton box must contain its own point")
	}
	if b.Contains(Point{Lat: 42.5001, Lon: 13.5}) {
		t.Fatal("singleton box must not contain a neighbour point")
	}
}

func TestHaversine_ZeroDistance(t *testing.T) {
	t.Parallel()

	p := Point{Lat: 55.7558, Lon: 37.6173} // Moscow
	if d := Haversine(p, p); d != 0 {
		t.Fatalf("distance to itself: got %v, want 0", d)
	}
}

func TestHaversine_Symmetry(t *testing.T) {
	t.Parallel()

	a := Point{Lat: 55.7558, Lon: 37.6173} // Moscow
	b := Point{Lat: 59.9343, Lon: 30.3351} // Saint Petersburg

	d1 := Haversine(a, b)
	d2 := Haversine(b, a)

	if math.Abs(d1-d2) > eps {
		t.Fatalf("asymmetry: %.18f vs %.18f", d1, d2)
	}
}

func TestHaversine_KnownValues(t *testing.T) {
	t.Parallel()

	// Reference: J. Williams, "Solid Geometry", great-circle distance
	// between LAX (33.9425, -118.4081) and JFK (40.6413, -73.7781)
	// is ~3971 km (±1 km).
	a := Point{Lat: 33.9425, Lon: -118.4081}
	b := Point{Lat: 40.6413, Lon: -73.7781}

	d := Haversine(a, b)
	if d < 3_969_000 || d > 3_980_000 {
		t.Fatalf("LAX-JFK distance: got %.0f m, want ~3 974 000 m", d)
	}
}

func TestHaversine_Antipodes(t *testing.T) {
	t.Parallel()

	// Antipodal points: distance must equal π·R.
	a := Point{Lat: 0, Lon: 0}
	b := Point{Lat: 0, Lon: 180}

	want := math.Pi * EarthRadiusMeters
	d := Haversine(a, b)

	if math.Abs(d-want) > 1e-6 {
		t.Fatalf("antipodal distance: got %.6f, want %.6f", d, want)
	}
}

func TestHaversine_EquatorCrossing(t *testing.T) {
	t.Parallel()

	// 1° longitude at the equator ≈ 111.32 km (= π·R/180).
	a := Point{Lat: 0, Lon: 0}
	b := Point{Lat: 0, Lon: 1}

	d := Haversine(a, b)
	want := math.Pi * EarthRadiusMeters / 180

	if math.Abs(d-want) > 1e-3 {
		t.Fatalf("equator 1° lon: got %.6f, want %.6f", d, want)
	}
}
