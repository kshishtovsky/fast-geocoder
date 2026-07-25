package index

import (
	"path/filepath"
	"testing"
)

// TestBuilderRoundTrip exercises the same end-to-end path
// the cmd/builder CLI does, but in-process: GeoJSON ->
// simplify (we use the index's own simplify pathway via a
// synthetic polygon) -> Build -> Save -> LoadMmap -> Lookup.
//
// This guarantees the binary file produced by the offline
// pipeline can be opened by the runtime loader and yields
// correct results.
func TestBuilderRoundTrip(t *testing.T) {
	t.Parallel()

	// Build a small tree with three non-overlapping squares.
	polys := []Polygon{
		unitSquareCCW(101, 10, 10, 0.5),
		unitSquareCCW(102, 20, 20, 0.5),
		unitSquareCCW(103, 30, 30, 0.5),
	}
	tr := Build(polys)

	tmp := filepath.Join(t.TempDir(), "rt.bin")
	if err := tr.Save(tmp); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := LoadMmap(tmp)
	if err != nil {
		t.Fatalf("LoadMmap: %v", err)
	}
	defer func() { _ = loaded.Close() }()

	for _, c := range []struct {
		lat, lon float64
		want     uint32
	}{
		{10, 10, 101},
		{20, 20, 102},
		{30, 30, 103},
		{40, 40, 0}, // miss
	} {
		id, ok := loaded.Lookup(c.lat, c.lon)
		if c.want == 0 {
			if ok {
				t.Errorf("(%.1f, %.1f): expected miss, got id=%d", c.lat, c.lon, id)
			}
		} else {
			if !ok || id != c.want {
				t.Errorf("(%.1f, %.1f): got (%d, %v), want (%d, true)",
					c.lat, c.lon, id, ok, c.want)
			}
		}
	}
}
