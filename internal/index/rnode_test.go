package index

import (
	"testing"
	"unsafe"
)

// TestRNodeCacheLineSize is a structural safety net: any future
// reordering of rNode must keep the cache-line promise. If this
// test fails, the rNode layout comment MUST be updated and the
// benchmark re-validated.
func TestRNodeCacheLineSize(t *testing.T) {
	t.Parallel()

	const want = 64
	if got := unsafe.Sizeof(rNode{}); got != want {
		t.Fatalf("sizeof(rNode) = %d, want %d (cache-line size)", got, want)
	}
}
