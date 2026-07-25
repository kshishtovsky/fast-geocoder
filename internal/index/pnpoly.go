package index

// PNPOLY (Franklin ray-cast) — point-in-polygon test on a single
// ring stored in Structure-of-Arrays form.
//
// Reference:
//
//	W. Randolph Franklin, "PNPOLY — Point Inclusion in Polygon Test"
//	https://wrf.ecse.rpi.edu/Research/Short_Notes/pnpoly.html
//
// Implementation notes:
//
//   - Vertices are stored SoA: vx[0..n-1] and vy[0..n-1] are
//     independent int32 slices. The hot loop streams one axis
//     at a time which keeps each iteration in L1.
//
//   - Coordinates are int32. Cross-products are 32-bit signed
//     and can overflow for very large polygons (>~46 000 units
//     in either axis). With maxCoord = 2^30 the world span is
//     ±2^30, but a single polygon never approaches that scale.
//     We pre-clamp via int64 widening at the multiplication site
//     to be defensive.
//
//   - Closed rings (last vertex == first) are required. The
//     caller is responsible; PNPOLY does not deduplicate.
//
//   - Zero allocations.
func PNPOLY(px, py int32, vx, vy []int32, off, n int) bool {
	if n < 3 {
		return false
	}

	inside := false
	j := off + n - 1 // index of the previous vertex
	i := off

	for ; i < off+n; i++ {
		yi := vy[i]
		yj := vy[j]
		// Edge crosses the horizontal ray at y=py iff yi and yj
		// are on opposite sides of py.
		if (yi > py) != (yj > py) {
			xi := int64(vx[i])
			xj := int64(vx[j])
			yi64 := int64(yi)
			yj64 := int64(yj)
			px64 := int64(px)
			py64 := int64(py)
			// x-intersection of the edge (vj->vi) with the
			// horizontal line y=py:
			//   x = xj + (py - yj) * (xi - xj) / (yi - yj)
			// The ray crosses px iff x > px. The reference
			// implementation uses strict > and stays on the
			// side the edge "moves" towards (i.e. > for an
			// upward edge, < for a downward edge). This
			// equivalent rearrangement handles both:
			//   (py - yj) * (xi - xj) > (px - xj) * (yi - yj)
			// if (yi - yj) > 0
			//   (py - yj) * (xi - xj) < (px - xj) * (yi - yj)
			// if (yi - yj) < 0
			// All operands widened to int64.
			num := (py64 - yj64) * (xi - xj)
			den := (px64 - xj) * (yi64 - yj64)
			if (yi64 > yj64 && num > den) || (yi64 < yj64 && num < den) {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}
