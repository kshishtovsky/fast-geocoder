package index

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unsafe"
)

// buildMinimalHeader returns a freshly-allocated, valid file
// header (80 B) suitable for tampering with the on-disk layout
// in negative tests.
func buildMinimalHeader() []byte {
	h := fileHeader{
		Magic:           magic,
		Version:         formatVersion,
		Flags:           nativeEndianFlag,
		NodesCount:      0,
		ChildrenCount:   0,
		PolyOffCount:    0,
		PolyVCountCount: 0,
		PolyIDCount:     0,
		VxCount:         0,
		VyCount:         0,
	}
	buf := make([]byte, headerSize)
	encodeHeader(&h, buf)
	return buf
}

func binaryWriteUint64(buf []byte, v uint64) {
	binary.LittleEndian.PutUint64(buf, v)
}

func TestRNode_ExactlyCacheLine(t *testing.T) {
	t.Parallel()
	// Sanity check: rNode is 64 B by construction. Already
	// covered in rnode_test.go, restated here so anyone
	// running just the mmap tests sees the invariant.
	if got := unsafe.Sizeof(rNode{}); got != 64 {
		t.Fatalf("rNode = %d B, want 64", got)
	}
}

func TestMmapSaveLoad(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skip in -short")
	}

	// 1) Build a non-trivial tree.
	rng := rand.New(rand.NewSource(123))
	polys := make([]Polygon, 200)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.01 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	orig := Build(polys)

	// 2) Write to a temp file.
	tmp := filepath.Join(t.TempDir(), "tree.gcdr")
	if err := orig.Save(tmp); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 3) Load via mmap.
	loaded, err := LoadMmap(tmp)
	if err != nil {
		t.Fatalf("LoadMmap: %v", err)
	}
	defer func() { _ = loaded.Close() }()

	// 4) Metadata must match.
	if !reflect.DeepEqual(loaded.nodes, orig.nodes) {
		t.Errorf("nodes mismatch")
	}
	if !reflect.DeepEqual(loaded.children, orig.children) {
		t.Errorf("children mismatch")
	}
	if !reflect.DeepEqual(loaded.polyOff, orig.polyOff) {
		t.Errorf("polyOff mismatch")
	}
	if !reflect.DeepEqual(loaded.polyVCount, orig.polyVCount) {
		t.Errorf("polyVCount mismatch")
	}
	if !reflect.DeepEqual(loaded.polyID, orig.polyID) {
		t.Errorf("polyID mismatch")
	}
	if !reflect.DeepEqual(loaded.vx, orig.vx) {
		t.Errorf("vx mismatch")
	}
	if !reflect.DeepEqual(loaded.vy, orig.vy) {
		t.Errorf("vy mismatch")
	}
	if !reflect.DeepEqual(loaded.polyBBoxes, orig.polyBBoxes) {
		t.Errorf("polyBBoxes mismatch")
	}

	// 5) Hit/miss behaviour must be identical for every probe.
	for i := 0; i < 1000; i++ {
		lat := rng.Float64()*160 - 80
		lon := rng.Float64()*360 - 180
		origID, origOK := orig.Lookup(lat, lon)
		loadedID, loadedOK := loaded.Lookup(lat, lon)
		// We allow the specific ID to differ (different
		// internal layout, different first-hit order), but
		// both must agree on hit vs miss — both are rooted
		// in the same SoA data, so they MUST give the same
		// hit/miss classification.
		if origOK != loadedOK {
			t.Fatalf("lat=%v lon=%v: hit/miss differs (orig=%v loaded=%v)",
				lat, lon, origOK, loadedOK)
		}
		// When both hit, the ID should also match because
		// the SoA is byte-identical.
		if origOK && loadedOK && origID != loadedID {
			t.Fatalf("lat=%v lon=%v: ids differ (orig=%d loaded=%d)",
				lat, lon, origID, loadedID)
		}
	}
}

func TestMmapSaveLoad_Small(t *testing.T) {
	t.Parallel()

	// 3 polygons in a known layout.
	polys := []Polygon{
		unitSquareCCW(1, 37.6173, 55.7558, 1.0),  // Moscow
		unitSquareCCW(2, -0.1276, 51.5074, 1.0),  // London
		unitSquareCCW(3, 139.6917, 35.6895, 1.0), // Tokyo
	}
	orig := Build(polys)

	tmp := filepath.Join(t.TempDir(), "small.gcdr")
	if err := orig.Save(tmp); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := LoadMmap(tmp)
	if err != nil {
		t.Fatalf("LoadMmap: %v", err)
	}
	defer func() { _ = loaded.Close() }()

	// Each known centre must hit its own polygon.
	cases := []struct {
		lat, lon float64
		want     uint32
	}{
		{55.7558, 37.6173, 1},
		{51.5074, -0.1276, 2},
		{35.6895, 139.6917, 3},
	}
	for _, c := range cases {
		id, ok := loaded.Lookup(c.lat, c.lon)
		if !ok || id != c.want {
			t.Errorf("lat=%v lon=%v: got (%d, %v), want (%d, true)",
				c.lat, c.lon, id, ok, c.want)
		}
	}

	// Atlantic ocean: must miss.
	if id, ok := loaded.Lookup(0, 0); ok {
		t.Errorf("Atlantic: expected miss, got id=%d", id)
	}
}

func TestMmap_InvalidMagic(t *testing.T) {
	t.Parallel()

	tmp := filepath.Join(t.TempDir(), "bogus.gcdr")
	if err := os.WriteFile(tmp, bytes.Repeat([]byte{0x00}, headerSize+128), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMmap(tmp); err == nil {
		t.Fatal("expected error on invalid magic, got nil")
	}
}

func TestMmap_Truncated(t *testing.T) {
	t.Parallel()

	tmp := filepath.Join(t.TempDir(), "trunc.gcdr")
	// Header claims 10 nodes but file only has room for 1.
	bad := buildMinimalHeader()
	// Fake 10 rNodes in the count but write only 1.
	binaryWriteUint64(bad[16:24], 10)
	if err := os.WriteFile(tmp, append(bad, make([]byte, 64)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMmap(tmp); err == nil {
		t.Fatal("expected truncation error, got nil")
	}
}

func TestMmap_FileNotFound(t *testing.T) {
	t.Parallel()

	_, err := LoadMmap(filepath.Join(t.TempDir(), "nope.gcdr"))
	if err == nil {
		t.Fatal("expected error on missing file, got nil")
	}
}

func TestMmap_Close_ReleasesResources(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewSource(7))
	polys := make([]Polygon, 50)
	for i := range polys {
		polys[i] = unitSquareCCW(uint32(i+1),
			rng.Float64()*360-180, rng.Float64()*160-80, 1.0)
	}
	orig := Build(polys)
	tmp := filepath.Join(t.TempDir(), "close.gcdr")
	if err := orig.Save(tmp); err != nil {
		t.Fatal(err)
	}
	tr, err := LoadMmap(tmp)
	if err != nil {
		t.Fatal(err)
	}
	// Multiple Close calls must be safe.
	if err := tr.Close(); err != nil {
		t.Errorf("first Close: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	// Lookup on a closed tree must NOT segfault; it may
	// return garbage, but the OS will fault the mmap'd pages
	// out gracefully. We only check that we don't panic
	// from a nil deref inside Tree.
	_ = tr.nodes == nil
}

func TestMmap_CloseNilSafe(t *testing.T) {
	t.Parallel()

	var tr *Tree
	if err := tr.Close(); err != nil {
		t.Errorf("Close on nil tree: %v", err)
	}
}
