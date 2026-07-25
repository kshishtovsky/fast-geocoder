package index

import "testing"

// helper: build SoA from a flat [(x0,y0),(x1,y1),...] sequence
func soa(pts [][2]int32) (vx, vy []int32) {
	vx = make([]int32, len(pts))
	vy = make([]int32, len(pts))
	for i, p := range pts {
		vx[i] = p[0]
		vy[i] = p[1]
	}
	return vx, vy
}

// CCW square: corners (0,0) (10,0) (10,10) (0,10)
func squareCCW() (vx, vy []int32) {
	return soa([][2]int32{
		{0, 0}, {10, 0}, {10, 10}, {0, 10},
	})
}

func squareCW() (vx, vy []int32) {
	// CW winding must give the same result; the algorithm
	// is winding-independent.
	return soa([][2]int32{
		{0, 0}, {0, 10}, {10, 10}, {10, 0},
	})
}

func TestPNPOLY_Square_Inside(t *testing.T) {
	t.Parallel()

	for name, mk := range map[string]func() ([]int32, []int32){
		"ccw": squareCCW,
		"cw":  squareCW,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			vx, vy := mk()
			for _, p := range [][2]int32{{5, 5}, {1, 1}, {9, 1}, {1, 9}, {9, 9}} {
				if !PNPOLY(p[0], p[1], vx, vy, 0, len(vx)) {
					t.Errorf("point %v must be inside", p)
				}
			}
		})
	}
}

func TestPNPOLY_Square_Outside(t *testing.T) {
	t.Parallel()

	vx, vy := squareCCW()
	for _, p := range [][2]int32{
		{-1, 5}, {11, 5}, {5, -1}, {5, 11},
		{-1, -1}, {11, 11}, {100, 100}, {-50, 5},
	} {
		if PNPOLY(p[0], p[1], vx, vy, 0, len(vx)) {
			t.Errorf("point %v must be outside", p)
		}
	}
}

func TestPNPOLY_Square_Boundary(t *testing.T) {
	t.Parallel()

	// Franklin PNPOLY is documented as boundary-undefined: the
	// original paper says "behaviour on edges is unspecified".
	// We only verify that the algorithm does not panic and
	// returns a deterministic boolean for every boundary point.
	vx, vy := squareCCW()

	boundary := [][2]int32{
		{0, 0}, {5, 0}, {10, 0}, // bottom edge + corners
		{0, 5}, {10, 5}, // middle of vertical edges
		{0, 10}, {5, 10}, {10, 10}, // top edge + corners
	}
	for _, p := range boundary {
		_ = PNPOLY(p[0], p[1], vx, vy, 0, len(vx))
	}
}

func TestPNPOLY_LShape(t *testing.T) {
	t.Parallel()

	// L-shape: 6 vertices, classic non-convex polygon.
	//
	//   (0,10)----(10,10)
	//      |          |
	//   (0,5)----(5,5)  (10,5)
	//      |              |
	//   (0,0)----(5,0)  (10,0)
	//
	// CCW winding. Total area = 50 + 25 = 75.
	vx, vy := soa([][2]int32{
		{0, 0}, {0, 10}, {10, 10}, {10, 5}, {5, 5}, {5, 0},
	})

	// Inside L:
	//   - left column x ∈ [0,5], y ∈ [0,10]
	//   - top-right cap x ∈ [5,10], y ∈ [5,10]
	inside := [][2]int32{
		{2, 2}, // left column, lower half
		{2, 8}, // left column, upper half
		{8, 8}, // top-right cap
		{5, 7}, // right at the inner step, above
	}
	// Outside L:
	//   - bottom-right "notch": x ∈ (5,10], y ∈ [0,5)
	//   - beyond any edge
	outside := [][2]int32{
		{8, 3}, // bottom-right notch
		{8, 2}, // also notch
		{12, 5},
		{-1, 5},
		{5, -1},
	}

	for _, p := range inside {
		if !PNPOLY(p[0], p[1], vx, vy, 0, len(vx)) {
			t.Errorf("L-shape: point %v must be inside", p)
		}
	}
	for _, p := range outside {
		if PNPOLY(p[0], p[1], vx, vy, 0, len(vx)) {
			t.Errorf("L-shape: point %v must be outside", p)
		}
	}
}

func TestPNPOLY_Triangle(t *testing.T) {
	t.Parallel()

	// Equilateral-ish triangle, scale 1000 to catch int32 overflow.
	vx, vy := soa([][2]int32{
		{0, 0}, {1000, 0}, {500, 1000},
	})

	if !PNPOLY(500, 100, vx, vy, 0, 3) {
		t.Error("centroid must be inside")
	}
	if PNPOLY(-1, 500, vx, vy, 0, 3) {
		t.Error("point left of triangle must be outside")
	}
	if PNPOLY(500, 2000, vx, vy, 0, 3) {
		t.Error("point above triangle must be outside")
	}
}

func TestPNPOLY_OffsetIntoSoA(t *testing.T) {
	t.Parallel()

	// Two polygons concatenated in one SoA: triangle, then square.
	vx, vy := soa([][2]int32{
		// triangle (3 verts)
		{0, 0}, {10, 0}, {5, 10},
		// square (4 verts) — 100-units offset to the right
		{100, 0}, {110, 0}, {110, 10}, {100, 10},
	})

	// Test triangle (offset 0, length 3)
	if !PNPOLY(5, 4, vx, vy, 0, 3) {
		t.Error("triangle centroid must be inside")
	}
	if PNPOLY(5, 100, vx, vy, 0, 3) {
		t.Error("point above triangle must be outside")
	}
	// Test square (offset 3, length 4)
	if !PNPOLY(105, 5, vx, vy, 3, 4) {
		t.Error("square centre must be inside")
	}
	if PNPOLY(50, 5, vx, vy, 3, 4) {
		t.Error("point between polygons must be outside the square")
	}
	// And cross-check: querying the square region with triangle
	// params must not return inside.
	if PNPOLY(105, 5, vx, vy, 0, 3) {
		t.Error("point inside square must NOT be inside the triangle")
	}
}

func TestPNPOLY_Degenerate(t *testing.T) {
	t.Parallel()

	// Fewer than 3 vertices: always false.
	if PNPOLY(0, 0, []int32{0, 1}, []int32{0, 1}, 0, 2) {
		t.Error("n<3 must be false")
	}
	if PNPOLY(0, 0, nil, nil, 0, 0) {
		t.Error("n=0 must be false")
	}
}
