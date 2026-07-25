// Package index implements a packed Hilbert R-Tree over an array
// of polygons stored in Structure-of-Arrays (SoA) form.
//
// Design pillars:
//
//   - One cache-line per node. Every rNode is 64 bytes, exactly
//     the size of a modern L1 line, so traversing a node never
//     spills to a second line. Four nodes share one 256-byte
//     line-fill buffer (typical Zen 5 / Skylake line size = 64 B).
//
//   - SoA vertex storage. All polygons share two int32 slices
//     (vx, vy). Random access into a single coordinate axis is a
//     contiguous cache line of 16 vertices, perfect for the
//     Franklin ray-cast PNPOLY which streams one axis at a time.
//
//   - Hilbert-packing. Polygons are sorted by the Hilbert value of
//     their bbox centre. This dramatically improves spatial
//     locality: leaves that are geographically close are stored
//     next to each other in the packed array.
//
//   - Zero-allocation hot path. Lookup is non-recursive with a
//     fixed-size stack ([16]uint32) baked into the receiver.
//     The traversal never allocates.
package index

import "math"

// -----------------------------------------------------------------------------
// Web Mercator projection (lat/lon float64 -> int32)
// -----------------------------------------------------------------------------

// maxCoord is 2^30: the half-range of int32 used for the projection.
// Anything outside is clipped to ±maxCoord (visible artifacts only
// beyond ±85.05113° latitude where Mercator diverges).
const maxCoord = 1 << 30

// latMaxDeg is the standard Web Mercator clip latitude.
const latMaxDeg = 85.05112878

// degToRad is π/180.
const degToRad = 0.017453292519943295

// ProjectLat converts latitude in degrees (WGS-84) to the int32
// Web-Mercator y coordinate. Latitude is clipped to ±85.05113°
// and scaled so that ±latMaxDeg maps to ±maxCoord.
//
// Hot path: zero allocation, branch-light.
func ProjectLat(latDeg float64) int32 {
	if latDeg > latMaxDeg {
		latDeg = latMaxDeg
	} else if latDeg < -latMaxDeg {
		latDeg = -latMaxDeg
	}
	// y = sin(degToRad * lat) maps [-90°, 90°] to [-1, 1] linearly.
	sinLat := math.Sin(latDeg * degToRad)
	return int32(sinLat * float64(maxCoord))
}

// ProjectLon converts longitude in degrees (WGS-84) to the int32
// Web-Mercator x coordinate. [-180, 180] -> [-maxCoord, maxCoord].
func ProjectLon(lonDeg float64) int32 {
	if lonDeg > 180.0 {
		lonDeg = 180.0
	} else if lonDeg < -180.0 {
		lonDeg = -180.0
	}
	return int32(lonDeg * float64(maxCoord) / 180.0)
}
