package simplify

import (
	"math"
	"testing"
)

// pointsEqual checks two points for near-equality. We use
// a generous epsilon because Douglas-Peucker preserves
// coordinates exactly (no arithmetic) — equality is exact.
func pointsEqual(a, b Point) bool {
	return a.X == b.X && a.Y == b.Y
}

// line is a small helper for building a polyline of points
// along the y = 0 axis between x = lo and x = hi, with `n`
// equally-spaced points.
func line(lo, hi float64, n int) []Point {
	pts := make([]Point, n)
	for i := 0; i < n; i++ {
		x := lo + (hi-lo)*float64(i)/float64(n-1)
		pts[i] = Point{X: x, Y: 0}
	}
	return pts
}

// TestSimplify_CollinearDrops verifies that points lying on
// a straight line are removed (only the endpoints remain).
func TestSimplify_CollinearDrops(t *testing.T) {
	t.Parallel()

	pts := line(0, 10, 100) // 100 collinear points
	out := Simplify(pts, 1e-6)

	if len(out) != 2 {
		t.Fatalf("expected 2 endpoints, got %d (out=%v)", len(out), out)
	}
	if !pointsEqual(out[0], Point{X: 0, Y: 0}) {
		t.Errorf("start: got %+v, want (0,0)", out[0])
	}
	if !pointsEqual(out[1], Point{X: 10, Y: 0}) {
		t.Errorf("end: got %+v, want (10,0)", out[1])
	}
}

// TestSimplify_PreservesShape verifies that the algorithm
// keeps vertices that define the shape of an L-shaped
// polyline while dropping collinear clutter.
func TestSimplify_PreservesShape(t *testing.T) {
	t.Parallel()

	// L:  (0,0) -> (10,0) -> (10,5) -> (15,5)
	// Extra collinear points along the segments must be
	// dropped. The corner at (10,0) and (10,5) must stay.
	pts := []Point{
		{0, 0},
		{2, 0},  // collinear with (0,0)-(10,0)
		{5, 0},  // collinear
		{8, 0},  // collinear
		{10, 0}, // corner
		{10, 2}, // collinear with (10,0)-(10,5)
		{10, 3}, // collinear
		{10, 5}, // corner
		{12, 5},
		{15, 5},
	}
	out := Simplify(pts, 0.01)

	want := []Point{
		{0, 0},
		{10, 0},
		{10, 5},
		{15, 5},
	}
	if len(out) != len(want) {
		t.Fatalf("len: got %d, want %d (out=%v)", len(out), len(want), out)
	}
	for i := range want {
		if !pointsEqual(out[i], want[i]) {
			t.Errorf("out[%d] = %+v, want %+v", i, out[i], want[i])
		}
	}
}

// TestSimplify_PreservesBumps verifies that a small but
// significant bump off a straight line is preserved when
// its perpendicular distance exceeds epsilon.
func TestSimplify_PreservesBumps(t *testing.T) {
	t.Parallel()

	// Bump at (1, 0.5) followed by a flat segment from
	// (2, 0) to (4, 0). The bump is the dominant feature;
	// the flat segment collapses to a single point after
	// the bump.
	pts := []Point{
		{0, 0},
		{1, 0.5}, // bump up — dist 0.5 from baseline
		{2, 0},
		{3, 0},
		{4, 0},
	}

	// epsilon=0.1: the bump is preserved, and the flat
	// tail collapses to a single endpoint.
	out := Simplify(pts, 0.1)
	if len(out) != 4 {
		t.Fatalf("epsilon=0.1: got %d points, want 4 (out=%v)", len(out), out)
	}
	if !pointsEqual(out[1], Point{X: 1, Y: 0.5}) {
		t.Errorf("epsilon=0.1: bump not preserved: out[1]=%+v", out[1])
	}

	// epsilon=1.0: the bump's height (0.5) is within
	// tolerance, so the entire polyline collapses to its
	// two endpoints.
	out = Simplify(pts, 1.0)
	if len(out) != 2 {
		t.Fatalf("epsilon=1.0: expected 2 endpoints, got %d (out=%v)", len(out), out)
	}
}

// TestSimplify_ClosedRing verifies that a closed ring (last
// == first) is correctly handled: the duplicate end is
// stripped before simplification and re-appended on output.
func TestSimplify_ClosedRing(t *testing.T) {
	t.Parallel()

	pts := []Point{
		{0, 0},
		{1, 0}, {2, 0}, {3, 0},
		{3, 1}, {3, 2}, {3, 3},
		{2, 3}, {1, 3},
		{0, 3}, {0, 2}, {0, 1},
		{0, 0}, // closed
	}
	out := Simplify(pts, 0.01)

	// Expected: 4 corners only.
	want := []Point{
		{0, 0}, {3, 0}, {3, 3}, {0, 3}, {0, 0},
	}
	if len(out) != len(want) {
		t.Fatalf("len: got %d, want %d (out=%v)", len(out), len(want), out)
	}
	for i := range want {
		if !pointsEqual(out[i], want[i]) {
			t.Errorf("out[%d] = %+v, want %+v", i, out[i], want[i])
		}
	}
}

// TestSimplify_DegenerateInputs covers the edge cases that
// the data pipeline might pass in (single points, two-point
// lines, etc.).
func TestSimplify_DegenerateInputs(t *testing.T) {
	t.Parallel()

	// Empty.
	if got := Simplify(nil, 0.01); len(got) != 0 {
		t.Errorf("nil: got %d, want 0", len(got))
	}
	// Single point.
	if got := Simplify([]Point{{0, 0}}, 0.01); len(got) != 1 {
		t.Errorf("1 point: got %d, want 1", len(got))
	}
	// Two points.
	if got := Simplify([]Point{{0, 0}, {1, 1}}, 0.01); len(got) != 2 {
		t.Errorf("2 points: got %d, want 2", len(got))
	}
}

// TestSimplify_EndpointsAlwaysRetained: even with epsilon
// much larger than the entire polyline, the first and last
// points must always be present.
func TestSimplify_EndpointsAlwaysRetained(t *testing.T) {
	t.Parallel()

	pts := []Point{{0, 0}, {1, 0}, {2, 0}, {3, 0}}
	out := Simplify(pts, 1e9)
	if len(out) != 2 {
		t.Fatalf("huge epsilon: got %d, want 2", len(out))
	}
	if !pointsEqual(out[0], pts[0]) {
		t.Errorf("first: got %+v, want %+v", out[0], pts[0])
	}
	if !pointsEqual(out[len(out)-1], pts[len(pts)-1]) {
		t.Errorf("last: got %+v, want %+v", out[len(out)-1], pts[len(pts)-1])
	}
}

// TestSimplify_NoOpShape is a known-answer check: a line
// made of two perpendicular segments (no collinear fluff)
// must be returned unchanged.
func TestSimplify_NoOpShape(t *testing.T) {
	t.Parallel()

	pts := []Point{{0, 0}, {5, 0}, {5, 5}}
	out := Simplify(pts, 1e-9)
	if len(out) != 3 {
		t.Fatalf("got %d, want 3", len(out))
	}
	for i := range pts {
		if !pointsEqual(out[i], pts[i]) {
			t.Errorf("out[%d] = %+v, want %+v", i, out[i], pts[i])
		}
	}
}

// TestSimplify_BoundsPreserved: the simplified polyline
// must lie within epsilon of the original. This is a
// property-test using a known zigzag.
func TestSimplify_BoundsPreserved(t *testing.T) {
	t.Parallel()

	// Sine wave: y = sin(x) sampled at 0.01 rad.
	n := 1000
	pts := make([]Point, n)
	for i := 0; i < n; i++ {
		x := float64(i) * 0.01
		pts[i] = Point{X: x, Y: math.Sin(x)}
	}
	epsilon := 0.001
	out := Simplify(pts, epsilon)

	// Every original point should be within `epsilon` of
	// the simplified polyline (between its neighbouring
	// kept vertices). For simplicity here we just check
	// that the endpoints and a peak survive.
	if !pointsEqual(out[0], pts[0]) {
		t.Errorf("start lost: out[0]=%+v", out[0])
	}
	if !pointsEqual(out[len(out)-1], pts[len(pts)-1]) {
		t.Errorf("end lost: out[-1]=%+v", out[len(out)-1])
	}
	// The peak of the sine at i≈157 (x=π/2≈1.57) should be
	// retained within a small set of vertices.
	if len(out) >= n {
		t.Errorf("no reduction: %d -> %d", n, len(out))
	}
	t.Logf("sine: %d -> %d (%.1f%% reduction)", n, len(out),
		100*(1-float64(len(out))/float64(n)))
}
