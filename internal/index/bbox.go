package index

// bbox is a 16-byte axis-aligned bounding box in the same
// int32 Mercator projection as vx, vy. It is the leaf-level
// pre-filter for PNPOLY: a point can only be inside a polygon
// if it lies inside the polygon's bbox. The hot path of
// Lookup tests px,py against this struct before calling
// PNPOLY, eliminating ~90% of ray-casts on the Natural
// Earth dataset.
//
// Layout (must remain exactly 16 bytes):
//
//	offset  size  field
//	  0      4    minX  int32
//	  4      4    minY  int32
//	  8      4    maxX  int32
//	 12      4    maxY  int32
//
// All fields are dense. Reordering would shift the type
// into a different size class and break the cache layout
// of the SoA polyBBoxes array (one bbox per cache line).
type bbox struct {
	minX, minY, maxX, maxY int32
}
