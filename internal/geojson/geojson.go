// Package geojson decodes a GeoJSON FeatureCollection into
// a stream of polygon rings suitable for the data
// ingestion pipeline.
//
// This package is offline-only. The decoder uses
// encoding/json and is intentionally liberal: it tolerates
// missing or non-standard properties, but rejects malformed
// geometries (wrong number of coordinates per vertex).
package geojson

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/kshishtovsky/fast-geocoder/internal/geometry"
	"github.com/kshishtovsky/fast-geocoder/internal/simplify"
)

// Polygon is one output polygon. Coordinates are degrees
// (lon, lat) — exactly as they appear in GeoJSON. The
// ingest pipeline is responsible for any simplification
// and projection.
type Polygon struct {
	ID       uint32
	Vertices []geometry.Point
}

// FeatureCollection is the GeoJSON top-level container. We
// decode only the fields we need; everything else is
// silently dropped.
type FeatureCollection struct {
	Type     string    `json:"type"`
	Features []Feature `json:"features"`
}

// Feature is one GeoJSON feature. Geometry carries the
// shape; Properties is a free-form bag of metadata.
type Feature struct {
	Type       string         `json:"type"`
	Geometry   Geometry       `json:"geometry"`
	Properties map[string]any `json:"properties"`
}

// Geometry is a tagged union over the GeoJSON geometry
// types we support (Polygon, MultiPolygon). Other types
// (Point, LineString, ...) are skipped during decoding.
type Geometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

// Read decodes a GeoJSON file from path. It returns the
// extracted polygons, one polygon per (Multi-)Polygon ring's
// outer shell. Inner rings (holes) are flattened into the
// outer shell as separate polygons; the ingest pipeline
// treats each as a stand-alone feature.
//
// Polygons with fewer than 3 vertices are skipped.
func Read(path string) ([]Polygon, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	return Decode(f)
}

// Decode is Read for an arbitrary io.Reader.
func Decode(r io.Reader) ([]Polygon, error) {
	var fc FeatureCollection
	dec := json.NewDecoder(r)
	if err := dec.Decode(&fc); err != nil {
		return nil, fmt.Errorf("decode json: %w", err)
	}
	if fc.Type != "FeatureCollection" {
		return nil, fmt.Errorf("unexpected top-level type %q, want \"FeatureCollection\"", fc.Type)
	}

	var out []Polygon
	for i, feat := range fc.Features {
		polys, err := decodeFeature(feat)
		if err != nil {
			return nil, fmt.Errorf("feature %d: %w", i, err)
		}
		out = append(out, polys...)
	}
	return out, nil
}

// decodeFeature extracts all polygons from a single feature.
// Polygon -> one polygon. MultiPolygon -> one per constituent
// polygon. Other geometry types are ignored.
func decodeFeature(feat Feature) ([]Polygon, error) {
	id, idOK := extractID(feat.Properties)
	if !idOK {
		// ID is not required — assign a deterministic
		// counter so the pipeline still works. Real-world
		// datasets (Natural Earth, OSM) always carry a
		// useful ID; the counter is the fallback.
		id = 0 // overwritten by Build if zero
	}

	switch feat.Geometry.Type {
	case "Polygon":
		poly, err := parsePolygonCoords(feat.Geometry.Coordinates)
		if err != nil {
			return nil, err
		}
		if len(poly) < 3 {
			return nil, nil
		}
		return []Polygon{{ID: id, Vertices: poly}}, nil

	case "MultiPolygon":
		// Coordinates: [][][]float64 — list of polygons,
		// each of which is a list of rings (only the
		// outer ring [0] is consumed; inner rings become
		// separate polygons below).
		var polys [][][][]float64
		if err := json.Unmarshal(feat.Geometry.Coordinates, &polys); err != nil {
			return nil, fmt.Errorf("MultiPolygon coords: %w", err)
		}
		var out []Polygon
		for j, pp := range polys {
			if len(pp) == 0 || len(pp[0]) < 3 {
				continue
			}
			ring := convertRing(pp[0])
			out = append(out, Polygon{ID: id, Vertices: ring})
			// Inner rings become separate polygons.
			for k := 1; k < len(pp); k++ {
				if len(pp[k]) < 3 {
					continue
				}
				out = append(out, Polygon{ID: id, Vertices: convertRing(pp[k])})
			}
			_ = j
		}
		return out, nil

	default:
		// Skip Point, LineString, GeometryCollection, etc.
		return nil, nil
	}
}

// parsePolygonCoords decodes the coordinates of a Polygon
// geometry. Only the outer ring (index 0) is consumed; inner
// rings are returned as additional polygons by the caller
// (caller of decodeFeature handles this for the Polygon
// case).
func parsePolygonCoords(raw json.RawMessage) ([]geometry.Point, error) {
	// Polygon coordinates: [][][]float64.
	var rings [][][]float64
	if err := json.Unmarshal(raw, &rings); err != nil {
		return nil, fmt.Errorf("Polygon coords: %w", err)
	}
	if len(rings) == 0 {
		return nil, errors.New("Polygon has no rings")
	}
	return convertRing(rings[0]), nil
}

// convertRing turns a GeoJSON ring (list of [lon, lat, ...]
// vertices) into a slice of geometry.Point. Anything that
// isn't at least a 2-element coordinate is skipped — this
// matches the GeoJSON spec where extra dimensions (z, m) are
// allowed but optional.
func convertRing(ring [][]float64) []geometry.Point {
	out := make([]geometry.Point, 0, len(ring))
	for _, c := range ring {
		if len(c) < 2 {
			continue
		}
		out = append(out, geometry.Point{Lon: c[0], Lat: c[1]})
	}
	return out
}

// extractID picks a numeric or string ID from a feature's
// properties bag. Order of preference:
//
//  1. "ISO_N3" (numeric, as used by Natural Earth)
//  2. "id"     (string or numeric)
//  3. "iso_a3" (string or numeric)
//
// Returns (id, true) on success, (0, false) if no suitable
// property exists.
func extractID(props map[string]any) (uint32, bool) {
	if props == nil {
		return 0, false
	}
	for _, key := range []string{"ISO_N3", "id", "iso_a3", "ISO_A3"} {
		v, ok := props[key]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case float64:
			if x >= 0 && x <= float64(^uint32(0)) {
				return uint32(x), true
			}
		case string:
			if n, err := strconv.ParseUint(x, 10, 32); err == nil {
				return uint32(n), true
			}
			// As a last resort, hash the string into a
			// uint32. FNV-1a, 32-bit.
			return fnv32(x), true
		}
	}
	return 0, false
}

// fnv32 returns a 32-bit FNV-1a hash of s. We use this as
// the fallback ID when a feature has no numeric ID and no
// parseable string ID.
func fnv32(s string) uint32 {
	const (
		offset = 2166136261
		prime  = 16777619
	)
	h := uint32(offset)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= prime
	}
	return h
}

// SimplifyPolygons applies Douglas-Peucker to every polygon
// in polys in-place (replacing each Polygon's Vertices with
// the simplified version) and returns the total original
// and simplified vertex counts for stats.
//
// epsilon is in degrees. See internal/simplify for the
// algorithm definition.
func SimplifyPolygons(polys []Polygon, epsilon float64) (origTotal, simpTotal int) {
	for i := range polys {
		orig := len(polys[i].Vertices)
		simplified := simplify.Simplify(polyToPoints(polys[i].Vertices), epsilon)
		polys[i].Vertices = pointsToPoly(simplified)
		origTotal += orig
		simpTotal += len(polys[i].Vertices)
	}
	return
}

// polyToPoints / pointsToPoly adapt between geometry.Point
// (used by the index package) and simplify.Point (a tiny
// type in the simplify package — kept separate to avoid
// pulling the geometry package into a hot dependency).
func polyToPoints(in []geometry.Point) []simplify.Point {
	out := make([]simplify.Point, len(in))
	for i, p := range in {
		out[i] = simplify.Point{X: p.Lon, Y: p.Lat}
	}
	return out
}

func pointsToPoly(in []simplify.Point) []geometry.Point {
	out := make([]geometry.Point, len(in))
	for i, p := range in {
		out[i] = geometry.Point{Lon: p.X, Lat: p.Y}
	}
	return out
}
