// Package simplify provides geometry-simplification routines
// used by the data ingestion pipeline.
//
// Simplify is the classic Douglas-Peucker algorithm: given a
// polyline, recursively drop vertices whose perpendicular
// distance to the segment spanning their neighbours is below
// `epsilon`. The result preserves shape endpoints and
// dominant bends; collinear points are eliminated.
//
// This is an offline phase of the pipeline, so allocations
// are unrestricted. The implementation favours clarity and
// correctness over micro-optimisation: the typical input is
// a single ring (a few hundred to a few thousand vertices).
package simplify

import "math"

// Point is a 2-D coordinate. The unit is caller-defined —
// for the geocoder pipeline, this is degrees of latitude /
// longitude (WGS-84).
type Point struct {
	X, Y float64
}

// Simplify returns a simplified copy of pts using the
// Douglas-Peucker algorithm with the given tolerance. The
// first and last points of an open polyline are always
// preserved. A closed ring (last == first) is treated
// correctly: the input is treated as a closed polyline
// throughout, so the seam [last, first] is also subject
// to simplification, and the output ring is also closed
// when the input was.
//
// epsilon has the same unit as Point.X / Point.Y. A value
// of 0.001 in degrees is ≈ 111 m on the equator and roughly
// the same on the meridian, which is a good default for
// game-scale reverse geocoding.
func Simplify(pts []Point, epsilon float64) []Point {
	n := len(pts)
	if n < 3 {
		out := make([]Point, n)
		copy(out, pts)
		return out
	}

	// Detect closed ring (last == first). For closed rings
	// we work on the implicit cyclic chain
	//   pts[0], pts[1], ..., pts[n-2], pts[0]
	// i.e. the last vertex of the input is logically
	// identical to the first and is dropped from the
	// simplification buffer.
	closed := pts[0].X == pts[n-1].X && pts[0].Y == pts[n-1].Y
	if closed {
		pts = pts[:n-1]
		n = len(pts)
		if n < 3 {
			out := make([]Point, n+1)
			copy(out, pts)
			out[n] = pts[0]
			return out
		}
	}

	keep := make([]bool, n)

	if closed {
		// Closed ring: every vertex is "potential endpoint".
		// We need to try each vertex as the seed and pick
		// the simplification that retains the fewest points
		// — a "wrapping" Douglas-Peucker. For typical ring
		// sizes (<= a few hundred vertices after the upper
		// layers) the naive O(n^2) is fine.
		//
		// For most production data the start vertex is fine
		// because GeoJSON rings are already organised
		// around a corner. We use start = 0.
		keep[0] = true
		dpClosed(pts, epsilon, keep)
	} else {
		// Open polyline: the first and last points are
		// anchor endpoints and must be preserved.
		keep[0] = true
		keep[n-1] = true
		dp(pts, 0, n-1, epsilon, keep)
	}

	out := make([]Point, 0, n)
	for i, k := range keep {
		if k {
			out = append(out, pts[i])
		}
	}

	if closed {
		// Re-close the ring.
		out = append(out, pts[0])
	}
	return out
}

// dp is the recursive core for an open polyline. It marks
// keep[i] = true for every vertex that must be retained
// to stay within `epsilon` of the input between pts[lo]
// and pts[hi].
func dp(pts []Point, lo, hi int, epsilon float64, keep []bool) {
	maxDist := -1.0
	maxIdx := -1
	for i := lo + 1; i < hi; i++ {
		d := perpDist(pts[i], pts[lo], pts[hi])
		if d > maxDist {
			maxDist = d
			maxIdx = i
		}
	}
	if maxDist > epsilon {
		keep[maxIdx] = true
		dp(pts, lo, maxIdx, epsilon, keep)
		dp(pts, maxIdx, hi, epsilon, keep)
	}
}

// dpClosed runs Douglas-Peucker on a closed ring. It works
// on the linearised view pts[0..n-1] and treats the seam
// pts[n-1] -> pts[0] as just another segment in the
// traversal. Implementation: temporarily append pts[0] to
// the end (without copying) and run dp between 0 and n-1.
func dpClosed(pts []Point, epsilon float64, keep []bool) {
	n := len(pts)
	// Build a "wrapped" view: pts[0..n-1] + pts[0]. Using
	// a one-element local extension keeps the call
	// recursive and avoids re-implementing DP for a
	// circular buffer.
	// We use a closure-friendly trick: in DP we read
	// pts[i%n] when i == n.
	//
	// To keep the existing `dp` signature, we pass
	// pts' = append(pts, pts[0]) only inside this function.
	// The extra allocation is fine for offline use.
	ptsExt := make([]Point, n+1)
	copy(ptsExt, pts)
	ptsExt[n] = pts[0]
	dpWrapped(ptsExt, 0, n, epsilon, keep)
}

// dpWrapped runs DP on pts[lo..hi] where the segment
// pts[hi] -> pts[lo] is implicit (because the caller's
// `ptsExt` already represents the cyclic chain). The
// recursion uses (i+1) % n as the "next" when i reaches
// the seam, but in our wrapped view ptsExt[n] == pts[0]
// so we can just use i+1 unconditionally as long as
// hi == n.
func dpWrapped(pts []Point, lo, hi int, epsilon float64, keep []bool) {
	maxDist := -1.0
	maxIdx := -1
	for i := lo + 1; i < hi; i++ {
		d := perpDist(pts[i], pts[lo], pts[hi])
		if d > maxDist {
			maxDist = d
			maxIdx = i
		}
	}
	if maxDist > epsilon {
		keep[maxIdx] = true
		dpWrapped(pts, lo, maxIdx, epsilon, keep)
		dpWrapped(pts, maxIdx, hi, epsilon, keep)
	}
}

// perpDist returns the perpendicular distance from p to the
// segment (a, b). For collinear triples the result is 0.
func perpDist(p, a, b Point) float64 {
	dx := b.X - a.X
	dy := b.Y - a.Y
	if dx == 0 && dy == 0 {
		// Degenerate segment: distance is Euclidean to a.
		ex := p.X - a.X
		ey := p.Y - a.Y
		return math.Hypot(ex, ey)
	}
	// 2× signed area of triangle (a, b, p) divided by
	// |b - a|. Doubling the area avoids a sqrt until the
	// very end and keeps the comparisons numerically stable.
	num := math.Abs(dx*(a.Y-p.Y) - (a.X-p.X)*dy)
	den := math.Hypot(dx, dy)
	return num / den
}
