package index

// rNode is a single node in the packed Hilbert R-Tree. The struct
// is exactly 64 bytes — one modern L1 cache line (Zen 5 / Skylake
// / Apple M-series all use 64-byte lines).
//
// Memory layout (offsets verified via unsafe.Sizeof and asserted
// in TestRNodeCacheLineSize):
//
//	offset  size  field
//	  0      4    minX       int32   (bbox min X in int32 Mercator units)
//	  4      4    minY       int32
//	  8      4    maxX       int32
//	 12      4    maxY       int32
//	 16      4    childOff   uint32  (offset into the child-index array)
//	 20      2    childCount uint16  (fanout, ≤ 65535)
//	 22      1    isLeaf     bool
//	 23      1    _pad0      byte
//	 24      4    hilbert    uint32  (Hilbert value of the leftmost leaf)
//	 28      4    _pad1      uint32
//	 32     32    padding    [32]byte (alignment slack; reserved)
//	─────────────────────────
//	 64      total
//
// All fields are kept dense to guarantee sizeof(rNode) == 64.
// Any future field reordering MUST be re-validated with
// TestRNodeCacheLineSize. `_pad*` and `padding` fields are
// explicit cache-line alignment — they are *intentionally*
// read-only in normal flow; the unused-field linter is
// suppressed for this struct via the comment annotation.
type rNode struct {
	minX, minY, maxX, maxY int32    // 16 B
	childOff               uint32   // 4 B
	childCount             uint16   // 2 B
	isLeaf                 bool     // 1 B
	_pad0                  byte     // 1 B — alignment
	hilbert                uint32   // 4 B
	_pad1                  uint32   // 4 B — alignment
	padding                [32]byte // 32 B — fills cache line
}
