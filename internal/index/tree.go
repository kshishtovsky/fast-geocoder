package index

import "math"

// Tree is a packed Hilbert R-Tree over a set of polygons stored
// in Structure-of-Arrays (SoA) form.
//
// Build is offline and may allocate freely. Lookup is the hot
// path and is zero-allocation: a fixed-size [16]uint32 stack
// lives on the receiver and the SoA slices are read directly.
//
// Layout invariants:
//   - t.nodes is a flat []rNode. Internal nodes (isLeaf == false)
//     come first, then leaves, with the root at the very end.
//   - t.children is a flat packed child-index array. The semantic
//     of each entry depends on the parent node:
//   - if parent.isLeaf == false, child is an index into t.nodes
//     (pointing at a node one level down);
//   - if parent.isLeaf == true, child is an index into t.polyIDs.
//   - t.vx, t.vy are the SoA vertex arrays. Polygons occupy a
//     contiguous range in each, indexed by [polyOff .. polyOff+polyVCount).
type Tree struct {
	nodes    []rNode
	children []uint32

	vx []int32
	vy []int32

	// polyMeta: for each polygon i, its offset into vx/vy, vertex
	// count and user-supplied ID. Indexed by the leaf-child value
	// (which is the position in this slice).
	polyOff    []uint32
	polyVCount []uint16
	polyID     []uint32

	// polyBBoxes is a parallel array of per-polygon AABBs
	// in the same int32 Mercator units as vx/vy. Indexed
	// the same way as the other polyMeta slices: by the
	// leaf-child value. Used by Lookup as a pre-filter
	// before calling PNPOLY: a point cannot be inside a
	// polygon unless it lies within the polygon's bbox.
	polyBBoxes []bbox

	// backend is non-nil if the Tree's slices are backed by
	// an mmap region (see LoadMmap). It must be released via
	// Close. For in-memory trees (Build) it stays nil.
	backend *mmapBackend
}

// Close releases the OS resources held by a mmap-loaded Tree.
// For in-memory trees (those created by Build), Close is a
// no-op. It is safe to call Close on a nil receiver.
func (t *Tree) Close() error {
	if t == nil || t.backend == nil {
		return nil
	}
	return t.backend.Close()
}

// Polygon is one input polygon. Vertices are (Lon, Lat) in
// WGS-84 degrees. They are projected to int32 Mercator units
// at Build time.
//
// The ring is treated as a closed polygon (no need to repeat
// the first vertex at the end). A polygon with fewer than 3
// vertices is rejected by Build.
type Polygon struct {
	ID  uint32
	Lon []float64
	Lat []float64
}

// fanout is the maximum number of children per node. It is
// chosen so the index side of an internal node (fanout × 4 B)
// plus the 32 B header still fits comfortably inside one cache
// line. With 10 000 leaves the tree depth is ⌈log_10(10 000)⌉=4.
const fanout = 10

// -----------------------------------------------------------------------------
// Build phase
// -----------------------------------------------------------------------------

// leafEntry is a working entry for one polygon at leaf level.
type leafEntry struct {
	polyOff    uint32
	polyVCount uint16
	minX, minY int32
	maxX, maxY int32
	hilbert    uint32
	origIdx    int // index into the original polys slice (for ID lookup)
}

// Build assembles a packed Hilbert R-Tree from the input polygons.
// Returns a *Tree ready for Lookup. Build is O(n log n) and
// allocates freely.
func Build(polys []Polygon) *Tree {
	t := &Tree{}
	if len(polys) == 0 {
		return t
	}

	// 1. Project vertices into SoA. Reject polygons with <3 verts.
	polyOff := make([]uint32, 0, len(polys))
	polyVCount := make([]uint16, 0, len(polys))
	polyID := make([]uint32, 0, len(polys))
	polyBBoxes := make([]bbox, 0, len(polys))
	entries := make([]leafEntry, 0, len(polys))

	for _, p := range polys {
		if len(p.Lat) < 3 || len(p.Lat) != len(p.Lon) {
			// Silently skip degenerate polygons; Build never errors
			// (callers can validate input upstream).
			continue
		}
		off := uint32(len(t.vx))
		// Project all vertices and update bbox in one pass.
		minX, maxX := int32(math.MaxInt32), int32(math.MinInt32)
		minY, maxY := int32(math.MaxInt32), int32(math.MinInt32)
		for k := 0; k < len(p.Lon); k++ {
			x := ProjectLon(p.Lon[k])
			y := ProjectLat(p.Lat[k])
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
			t.vx = append(t.vx, x)
			t.vy = append(t.vy, y)
		}
		polyOff = append(polyOff, off)
		polyVCount = append(polyVCount, uint16(len(p.Lon)))
		polyID = append(polyID, p.ID)
		polyBBoxes = append(polyBBoxes, bbox{minX: minX, minY: minY, maxX: maxX, maxY: maxY})
		// Hilbert value at the centre of the bbox.
		cx := (minX + maxX) / 2
		cy := (minY + maxY) / 2
		// origIdx is the position of this polygon WITHIN the
		// polyMeta slices. We capture it BEFORE appending so
		// the index is the current length (0, 1, 2, ...).
		origIdx := len(polyOff) - 1
		entries = append(entries, leafEntry{
			polyOff:    off,
			polyVCount: uint16(len(p.Lon)),
			minX:       minX, minY: minY,
			maxX: maxX, maxY: maxY,
			hilbert: hilbertXY(cx, cy),
			origIdx: origIdx,
		})
	}
	t.polyOff = polyOff
	t.polyVCount = polyVCount
	t.polyID = polyID
	t.polyBBoxes = polyBBoxes

	if len(entries) == 0 {
		return t
	}

	// 2. Sort by Hilbert value (stable to preserve input order on ties).
	sortLeafEntries(entries)

	// 3. Build levels bottom-up. Each level is a slice of "boxes":
	//    a tight bbox + the list of children indices that fall inside.
	type box struct {
		minX, minY, maxX, maxY int32
		hilbert                uint32
		// For leaves: indices into polyMeta (and entries). For
		// internal nodes: indices into the next-lower level's
		// boxes. The two representations are equivalent in terms
		// of fanout bookkeeping — we only care about child indices.
		childIdx []uint32
	}

	makeLevel := func(boxes []box) []box {
		out := make([]box, 0, len(boxes)/fanout+1)
		for i := 0; i < len(boxes); i += fanout {
			j := i + fanout
			if j > len(boxes) {
				j = len(boxes)
			}
			b := boxes[i]
			for k := i + 1; k < j; k++ {
				c := boxes[k]
				if c.minX < b.minX {
					b.minX = c.minX
				}
				if c.maxX > b.maxX {
					b.maxX = c.maxX
				}
				if c.minY < b.minY {
					b.minY = c.minY
				}
				if c.maxY > b.maxY {
					b.maxY = c.maxY
				}
			}
			b.childIdx = make([]uint32, 0, j-i)
			out = append(out, b)
		}
		return out
	}

	// First, leaf-level boxes: each box holds up to fanout polygons.
	leafLevel := make([]box, 0, len(entries)/fanout+1)
	for i := 0; i < len(entries); i += fanout {
		j := i + fanout
		if j > len(entries) {
			j = len(entries)
		}
		b := box{
			minX:    entries[i].minX,
			minY:    entries[i].minY,
			maxX:    entries[i].maxX,
			maxY:    entries[i].maxY,
			hilbert: entries[i].hilbert,
		}
		for k := i + 1; k < j; k++ {
			e := entries[k]
			if e.minX < b.minX {
				b.minX = e.minX
			}
			if e.maxX > b.maxX {
				b.maxX = e.maxX
			}
			if e.minY < b.minY {
				b.minY = e.minY
			}
			if e.maxY > b.maxY {
				b.maxY = e.maxY
			}
		}
		// Initialise childIdx after we know j.
		b.childIdx = make([]uint32, 0, j-i)
		leafLevel = append(leafLevel, b)
	}

	// Fill leaf childIdx with polygon indices (into polyMeta).
	for i := range leafLevel {
		lo := i * fanout
		hi := lo + fanout
		if hi > len(entries) {
			hi = len(entries)
		}
		// We need to use ORIGINAL polygon indices so the leaf-child
		// refers back to the right entry in polyMeta. But after
		// sorting by Hilbert the position in `entries` is the
		// canonical leaf position, and `polyMeta` was built in
		// the original order. We must rebuild polyMeta in the
		// Hilbert order, OR keep two parallel slices.
		//
		// To keep the code straightforward: at the end we will
		// reorder t.poly* in Hilbert order. For now, store the
		// position in `entries` directly — we'll fix polyMeta
		// afterwards.
		for k := lo; k < hi; k++ {
			leafLevel[i].childIdx = append(leafLevel[i].childIdx, uint32(k))
		}
	}

	// Now go up the levels.
	allLevels := make([][]box, 0, 8)
	allLevels = append(allLevels, leafLevel)
	cur := leafLevel
	for len(cur) > 1 {
		// Build children first (parent boxes reference children by index).
		next := makeLevel(cur)
		// Fill childIdx for `next` from `cur`.
		gi := 0
		for i := 0; i < len(cur); i += fanout {
			j := i + fanout
			if j > len(cur) {
				j = len(cur)
			}
			for k := i; k < j; k++ {
				next[gi].childIdx = append(next[gi].childIdx, uint32(k))
			}
			gi++
		}
		allLevels = append(allLevels, next)
		cur = next
	}

	// 4. Reorder polyMeta in Hilbert order. The Hilbert sort
	// permutes `entries`; we must permute t.poly* accordingly.
	// Easiest: rebuild the meta slices in the new order.
	// polyBBoxes is parallel to the other polyMeta arrays
	// and must be reordered with them — otherwise Lookup's
	// bbox pre-check would read the bbox of a *different*
	// polygon and could reject points that PNPOLY would
	// otherwise accept.
	newPolyOff := make([]uint32, len(entries))
	newPolyVCount := make([]uint16, len(entries))
	newPolyID := make([]uint32, len(entries))
	newPolyBBoxes := make([]bbox, len(entries))
	for newIdx, e := range entries {
		// `e.origIdx` is the original polygon index in the
		// input (and the original polyMeta). We move it to
		// newIdx. origIdx is bounded by len(t.polyOff) by
		// construction in the build loop above.
		newPolyOff[newIdx] = t.polyOff[e.origIdx]
		newPolyVCount[newIdx] = t.polyVCount[e.origIdx]
		newPolyID[newIdx] = t.polyID[e.origIdx]
		newPolyBBoxes[newIdx] = t.polyBBoxes[e.origIdx]
	}
	t.polyOff = newPolyOff
	t.polyVCount = newPolyVCount
	t.polyID = newPolyID
	t.polyBBoxes = newPolyBBoxes

	// 5. Lay out nodes top-down. Final order in t.nodes:
	//    [ root, root's children, ..., leaves ].
	//    `allLevels[len-1]` is the root, `allLevels[0]` is the leaves.
	//    We pre-compute base indices and the total node count.
	nodeCountPerLevel := make([]int, len(allLevels))
	for i, lv := range allLevels {
		nodeCountPerLevel[i] = len(lv)
	}
	baseIdx := make([]int, len(allLevels))
	baseIdx[len(allLevels)-1] = 0
	for i := len(allLevels) - 2; i >= 0; i-- {
		baseIdx[i] = baseIdx[i+1] + nodeCountPerLevel[i+1]
	}
	totalNodes := baseIdx[0] + nodeCountPerLevel[0]
	t.nodes = make([]rNode, totalNodes)

	// Pre-allocate the children array: every internal node can
	// have up to fanout children; every leaf has its fanout polygons.
	totalChildren := 0
	for i := 0; i < len(allLevels)-1; i++ {
		// level i is one level below allLevels[i+1]'s children.
		// allLevels[i+1] holds the parents; each parent has up
		// to fanout children in level i.
		totalChildren += nodeCountPerLevel[i+1] * fanout
	}
	totalChildren += nodeCountPerLevel[0] * fanout // leaves
	t.children = make([]uint32, 0, totalChildren)

	// Fill nodes top-down.
	for li := len(allLevels) - 1; li >= 0; li-- {
		lv := allLevels[li]
		base := baseIdx[li]
		for gi, b := range lv {
			idx := base + gi
			t.nodes[idx] = rNode{
				minX:    b.minX,
				minY:    b.minY,
				maxX:    b.maxX,
				maxY:    b.maxY,
				hilbert: b.hilbert,
			}
			if li == 0 {
				// Leaf.
				t.nodes[idx].isLeaf = true
				t.nodes[idx].childOff = uint32(len(t.children))
				t.nodes[idx].childCount = uint16(len(b.childIdx))
				t.children = append(t.children, b.childIdx...)
			} else {
				// Internal: children point at nodes in
				// allLevels[li-1]. We translate the
				// local index c to a global node index.
				t.nodes[idx].isLeaf = false
				t.nodes[idx].childOff = uint32(len(t.children))
				t.nodes[idx].childCount = uint16(len(b.childIdx))
				base := uint32(baseIdx[li-1])
				translated := make([]uint32, len(b.childIdx))
				for k, c := range b.childIdx {
					translated[k] = base + c
				}
				t.children = append(t.children, translated...)
			}
		}
	}

	return t
}

// no debug helpers; production-clean code only.
