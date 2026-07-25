package index

import (
	"math"
	"testing"
)

const coordEps = 1 // 1 int32 unit ≈ 4 cm at the equator

func TestProjectLat_Equator(t *testing.T) {
	t.Parallel()

	if got := ProjectLat(0); got != 0 {
		t.Errorf("ProjectLat(0): got %d, want 0", got)
	}
}

func TestProjectLat_Poles(t *testing.T) {
	t.Parallel()

	// ±90° → near ±maxCoord (off by clipping; latMaxDeg maps to
	// sin(85.05°) ≈ 0.996, so result ≈ ±2^30 * 0.996).
	got := ProjectLat(90)
	if math.Abs(float64(got)-float64(maxCoord)*math.Sin(latMaxDeg*degToRad)) > 1 {
		t.Errorf("ProjectLat(90): got %d, want near %d", got, int32(float64(maxCoord)*math.Sin(latMaxDeg*degToRad)))
	}
}

func TestProjectLat_Clipping(t *testing.T) {
	t.Parallel()

	if got := ProjectLat(100); got != ProjectLat(latMaxDeg) {
		t.Errorf("ProjectLat(100) should be clipped to latMaxDeg: got %d, want %d", got, ProjectLat(latMaxDeg))
	}
	if got := ProjectLat(-100); got != ProjectLat(-latMaxDeg) {
		t.Errorf("ProjectLat(-100) should be clipped to -latMaxDeg: got %d, want %d", got, ProjectLat(-latMaxDeg))
	}
}

func TestProjectLat_Monotonic(t *testing.T) {
	t.Parallel()

	// Strict monotonicity holds only when the input step exceeds
	// the projection's per-degree resolution. Near the poles a
	// single degree is ~4 cm / 3600 ≈ 0.01 unit, below the
	// int32 rounding step. We sample 1° in the equatorial band
	// where the projection step is large.
	prev := ProjectLat(-80)
	for lat := -79.0; lat <= 79.0; lat += 1.0 {
		cur := ProjectLat(lat)
		if cur <= prev {
			t.Fatalf("non-monotonic at lat=%v: prev=%d cur=%d", lat, prev, cur)
		}
		prev = cur
	}
}

func TestProjectLon_Boundaries(t *testing.T) {
	t.Parallel()

	if got := ProjectLon(0); got != 0 {
		t.Errorf("ProjectLon(0): got %d, want 0", got)
	}
	if got := ProjectLon(180); got != maxCoord {
		t.Errorf("ProjectLon(180): got %d, want %d", got, maxCoord)
	}
	if got := ProjectLon(-180); got != -maxCoord {
		t.Errorf("ProjectLon(-180): got %d, want %d", got, -maxCoord)
	}
}

func TestProjectLon_Clipping(t *testing.T) {
	t.Parallel()

	if got := ProjectLon(200); got != maxCoord {
		t.Errorf("ProjectLon(200) should be clipped: got %d, want %d", got, maxCoord)
	}
	if got := ProjectLon(-200); got != -maxCoord {
		t.Errorf("ProjectLon(-200) should be clipped: got %d, want %d", got, -maxCoord)
	}
}

func TestProjectLon_Linear(t *testing.T) {
	t.Parallel()

	// 1° longitude at the equator should map to maxCoord/180 units.
	if got := ProjectLon(1) - ProjectLon(0); got < maxCoord/180-coordEps || got > maxCoord/180+coordEps {
		t.Errorf("ProjectLon(1) step: got %d, want %d", got, maxCoord/180)
	}
}

func TestRoundTrip_Mercator(t *testing.T) {
	t.Parallel()

	// For points well inside the clipping range, lat should round-trip
	// to within ~1 m (the projection is lossy at high latitudes due
	// to the sin(lat) formula).
	cases := []struct{ lat, lon float64 }{
		{0, 0}, {45, 90}, {-30, -60}, {10, 20},
	}
	for _, c := range cases {
		py := ProjectLat(c.lat)
		px := ProjectLon(c.lon)

		// Round-trip back to degrees. The y projection is
		// sin(lat) -> asin() recovers lat exactly (modulo
		// int32 rounding).
		latBack := math.Asin(float64(py)/float64(maxCoord)) / degToRad
		lonBack := float64(px) * 180.0 / float64(maxCoord)

		if math.Abs(latBack-c.lat) > 0.01 {
			t.Errorf("lat round-trip: %v -> %d -> %v", c.lat, py, latBack)
		}
		if math.Abs(lonBack-c.lon) > 0.01 {
			t.Errorf("lon round-trip: %v -> %d -> %v", c.lon, px, lonBack)
		}
	}
}
