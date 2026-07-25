package geometry

import "math"

// BoundingBox is an axis-aligned rectangle in geographic coordinates.
// Min must be the south-west corner, Max the north-east corner.
// A degenerate box (Min == Max) represents a single point.
type BoundingBox struct {
	Min Point
	Max Point
}

// Contains reports whether p lies inside the box, including its
// boundary. It is a leaf operation: zero allocations, branchless
// -friendly comparison sequence.
func (b BoundingBox) Contains(p Point) bool {
	return p.Lat >= b.Min.Lat &&
		p.Lat <= b.Max.Lat &&
		p.Lon >= b.Min.Lon &&
		p.Lon <= b.Max.Lon
}

// EarthRadiusMeters is the mean WGS-84 spherical radius. Exposed
// as a constant so tests can compare against the closed-form value.
const EarthRadiusMeters = 6371008.8

// Haversine returns the great-circle distance in meters between
// a and b on a sphere of radius EarthRadiusMeters.
//
// a, b are passed by value. The function performs no heap
// allocations.
func Haversine(a, b Point) float64 {
	lat1 := a.Lat * math.Pi / 180
	lat2 := b.Lat * math.Pi / 180
	dLat := (b.Lat - a.Lat) * math.Pi / 180
	dLon := (b.Lon - a.Lon) * math.Pi / 180

	sinDLat := math.Sin(dLat / 2)
	sinDLon := math.Sin(dLon / 2)

	h := sinDLat*sinDLat +
		math.Cos(lat1)*math.Cos(lat2)*sinDLon*sinDLon

	return 2 * EarthRadiusMeters * math.Asin(math.Sqrt(h))
}
