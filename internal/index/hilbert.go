package index

// Hilbert value computation for a 2-D point in a 2^k × 2^k grid.
//
// We use a 16-bit-per-axis grid (k=16, total 32-bit Hilbert value),
// which gives enough resolution to spatially order 4 billion points
// in a Mercator-projected world.
//
// Reference: John Skilling, "Programming the Hilbert curve", AIP
// Conference Series 707 (2004), pp. 381–387. The implementation
// here is the iterative XY-to-d variant (Wikipedia also lists an
// equivalent form).
//
// Normalisation: input (x, y) are int32 in [-maxCoord, maxCoord]
// (≈ ±2^30). We shift to [0, 2^16) by masking off the low bits.
// This is O(k) = O(16) and zero-allocation.
const hilbertBits = 16

// hilbertXY returns the 32-bit Hilbert distance for a point
// (x, y) where x and y are int32 in [-maxCoord, maxCoord].
// Output is a monotonic spatial order: close points have
// (usually) close Hilbert values.
func hilbertXY(x, y int32) uint32 {
	// Map [-maxCoord, maxCoord] -> [0, 2^16).
	// We do not bother with full 32-bit resolution because
	// 16 bits per axis = 65536×65536 = ~1.6 m at the equator
	// per cell, fine for spatial ordering of polygons.
	var (
		rx uint32
		ry uint32
		d  uint32
	)
	// Convert int32 to non-negative 17-bit then mask to 16.
	// 0xFFFF trick: (x + (1<<30)) >> 14.
	rx = uint32(x+maxCoord) >> (30 - hilbertBits)
	ry = uint32(y+maxCoord) >> (30 - hilbertBits)

	for s := uint32(1) << (hilbertBits - 1); s > 0; s >>= 1 {
		rx0 := (rx & s) != 0
		ry0 := (ry & s) != 0
		switch {
		case !rx0 && !ry0:
			// no-op
		case rx0 && !ry0:
			d ^= s - 1 // flip
			rx ^= s    // flip
		case !rx0 && ry0:
			rx ^= s
			ry ^= s
		default: // rx0 && ry0
			d ^= s - 1
			ry ^= s
		}
	}
	return d
}
