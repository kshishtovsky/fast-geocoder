package index

import (
	"testing"
	"unsafe"
)

// TestBBox_ExactlySixteenBytes guards the cache-line layout
// of the per-polygon bbox array. polyBBoxes is read as a
// stream of 16-byte structs, so any padding introduced by
// the Go compiler would double the on-disk size of the
// section.
func TestBBox_ExactlySixteenBytes(t *testing.T) {
	t.Parallel()

	const want = 16
	if got := unsafe.Sizeof(bbox{}); got != want {
		t.Fatalf("sizeof(bbox) = %d, want %d", got, want)
	}
}
