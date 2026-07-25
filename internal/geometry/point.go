// Package geometry provides zero-allocation value-type primitives
// (Point, BoundingBox) and the haversine distance formula used by
// the spatial index of the reverse geocoding engine.
package geometry

// Point represents a geographic coordinate on the WGS-84 ellipsoid
// approximation (sphere). Values are degrees: Lat ∈ [-90, 90],
// Lon ∈ [-180, 180]. Pass by value — Point is a 16-byte struct
// that lives on the stack and is CPU-register friendly.
type Point struct {
	Lat float64
	Lon float64
}
