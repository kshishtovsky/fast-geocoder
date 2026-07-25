package index

// Lookup finds the polygon (if any) that contains the point
// (latDeg, lonDeg). Returns (polyID, true) on hit, (0, false)
// on miss.
//
// Hot path: zero heap allocations. The traversal is recursive
// — Go's growable call stack handles depth transparently and
// the function is small enough to inline. Total stack usage
// is bounded by tree depth × per-frame size, which for
// fanout=10 over 1M polygons is ~6 frames × 64 B = 384 B.
//
// Strategy: descend into children in best-first order
// (smallest bbox area first). Bail out on the first hit.
func (t *Tree) Lookup(latDeg, lonDeg float64) (uint32, bool) {
	if len(t.nodes) == 0 {
		return 0, false
	}
	px := ProjectLon(lonDeg)
	py := ProjectLat(latDeg)
	return t.lookupNode(0, px, py)
}

func (t *Tree) lookupNode(idx uint32, px, py int32) (uint32, bool) {
	n := t.nodes[idx]
	if px < n.minX || px > n.maxX || py < n.minY || py > n.maxY {
		return 0, false
	}
	if n.isLeaf {
		co := n.childOff
		for k := uint32(0); k < uint32(n.childCount); k++ {
			polyIdx := t.children[co+k]
			// Pre-filter: the point can only be inside
			// this polygon if it lies within the polygon's
			// own bounding box. The leaf's own bbox is
			// already checked above, but the leaf holds
			// up to fanout polygons whose bboxes are
			// arbitrarily smaller. Skipping the ray-cast
			// for non-overlapping polygons is the single
			// biggest optimisation in the pipeline.
			b := t.polyBBoxes[polyIdx]
			if px < b.minX || px > b.maxX || py < b.minY || py > b.maxY {
				continue
			}
			off := t.polyOff[polyIdx]
			count := int(t.polyVCount[polyIdx])
			if PNPOLY(px, py, t.vx, t.vy, int(off), count) {
				return t.polyID[polyIdx], true
			}
		}
		return 0, false
	}

	// Internal node: collect matching children and try
	// them in order of increasing bbox area (most
	// specific first). Inlined sort for up to 10 items.
	co := n.childOff
	cc := uint32(n.childCount)
	var childScratch [16]struct {
		idx  uint32
		area uint64
	}
	ns := 0
	for k := uint32(0); k < cc; k++ {
		child := t.children[co+k]
		c := t.nodes[child]
		if px < c.minX || px > c.maxX || py < c.minY || py > c.maxY {
			continue
		}
		w := uint64(c.maxX - c.minX)
		h := uint64(c.maxY - c.minY)
		childScratch[ns].idx = child
		childScratch[ns].area = w * h
		ns++
	}
	for i := 1; i < ns; i++ {
		j := i
		for j > 0 && childScratch[j].area < childScratch[j-1].area {
			childScratch[j], childScratch[j-1] = childScratch[j-1], childScratch[j]
			j--
		}
	}
	for i := 0; i < ns; i++ {
		if id, ok := t.lookupNode(childScratch[i].idx, px, py); ok {
			return id, true
		}
	}
	return 0, false
}
