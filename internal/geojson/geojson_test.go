package geojson

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kshishtovsky/fast-geocoder/internal/geometry"
)

const smallGeoJSON = `{
  "type": "FeatureCollection",
  "features": [
    {
      "type": "Feature",
      "properties": {"ISO_N3": 643, "name": "Russia"},
      "geometry": {
        "type": "Polygon",
        "coordinates": [[
          [37, 55], [38, 55], [38, 56], [37, 56], [37, 55]
        ]]
      }
    },
    {
      "type": "Feature",
      "properties": {"id": "uk", "name": "United Kingdom"},
      "geometry": {
        "type": "MultiPolygon",
        "coordinates": [
          [[ [0, 51], [1, 51], [1, 52], [0, 52], [0, 51] ]],
          [[ [-1, 55], [0, 55], [0, 56], [-1, 56], [-1, 55] ]]
        ]
      }
    }
  ]
}`

func TestRead_Polygon(t *testing.T) {
	t.Parallel()

	polys, err := Decode(strings.NewReader(smallGeoJSON))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(polys) != 3 {
		t.Fatalf("got %d polygons, want 3 (1 from Russia, 2 from UK MultiPolygon)", len(polys))
	}
	// First polygon: Russia.
	if polys[0].ID != 643 {
		t.Errorf("polys[0].ID: got %d, want 643", polys[0].ID)
	}
	if len(polys[0].Vertices) != 5 {
		// Russia ring is closed: 4 corners + closing repeat.
		t.Errorf("polys[0].Vertices: got %d, want 5 (4 corners + closing repeat)", len(polys[0].Vertices))
	}
	if polys[0].Vertices[0].Lon != 37 || polys[0].Vertices[0].Lat != 55 {
		t.Errorf("polys[0].Vertices[0]: got %+v, want (37, 55)", polys[0].Vertices[0])
	}
}

func TestRead_MultiPolygon(t *testing.T) {
	t.Parallel()

	polys, err := Decode(strings.NewReader(smallGeoJSON))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	// polys[1] and polys[2] are the two UK rings.
	for i := 1; i <= 2; i++ {
		// ID was a string, not numeric — extractID hashes it.
		if polys[i].ID == 0 {
			t.Errorf("polys[%d].ID is 0; expected FNV hash of 'uk'", i)
		}
		if polys[i].ID != polys[1].ID {
			t.Errorf("polys[1] and polys[2] IDs differ: %d vs %d", polys[1].ID, polys[2].ID)
		}
	}
}

func TestRead_InvalidTopLevel(t *testing.T) {
	t.Parallel()

	_, err := Decode(strings.NewReader(`{"type": "GeometryCollection", "features": []}`))
	if err == nil {
		t.Fatal("expected error for non-FeatureCollection root")
	}
}

func TestRead_FileNotFound(t *testing.T) {
	t.Parallel()

	_, err := Read(filepath.Join(t.TempDir(), "nope.geojson"))
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestRead_IgnoresUnsupportedGeometry(t *testing.T) {
	t.Parallel()

	doc := `{
	  "type": "FeatureCollection",
	  "features": [
	    {
	      "type": "Feature",
	      "properties": {"ISO_N3": 1},
	      "geometry": {
	        "type": "Point",
	        "coordinates": [0, 0]
	      }
	    }
	  ]
	}`
	polys, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(polys) != 0 {
		t.Errorf("Point geometry should be ignored, got %d polygons", len(polys))
	}
}

func TestSimplifyPolygons(t *testing.T) {
	t.Parallel()

	// 13-vertex closed ring: 4-corner square + collinear
	// fluff along each side. After DP at epsilon=0.01 we
	// should keep at most 5 (4 corners + closing repeat).
	polys := []Polygon{
		{
			ID: 1,
			Vertices: []geometry.Point{
				{Lon: 0, Lat: 0}, {Lon: 1, Lat: 0}, {Lon: 2, Lat: 0}, {Lon: 3, Lat: 0},
				{Lon: 3, Lat: 1}, {Lon: 3, Lat: 2}, {Lon: 3, Lat: 3},
				{Lon: 2, Lat: 3}, {Lon: 1, Lat: 3}, {Lon: 0, Lat: 3},
				{Lon: 0, Lat: 2}, {Lon: 0, Lat: 1}, {Lon: 0, Lat: 0},
			},
		},
	}
	orig, simp := SimplifyPolygons(polys, 0.01)
	if orig != 13 {
		t.Errorf("orig: got %d, want 13", orig)
	}
	if simp > 5 {
		t.Errorf("simp: got %d, want ≤ 5", simp)
	}
	if simp < 4 {
		t.Errorf("simp: got %d, want ≥ 4 (corners must be kept)", simp)
	}
}
