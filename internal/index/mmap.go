package index

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"reflect"
	"syscall"
	"unsafe"
)

// -----------------------------------------------------------------------------
// Binary file format
// -----------------------------------------------------------------------------
//
// File layout (all little-endian; matches the host on x86-64):
//
//	┌───────────── Header (headerSize bytes — 96) ─────────┐
//	│ off  size  field                                      │
//	│   0    4   magic   [4]byte{'G','C','D','R'}           │
//	│   4    4   version uint32 (currently = 2)             │
//	│   8    4   flags   uint32 (bit 0 = native endian)     │
//	│  12    4   _pad0   uint32 (alignment to 8)            │
//	│  16    8   nodesCount     uint64                      │
//	│  24    8   childrenCount  uint64                      │
//	│  32    8   polyOffCount   uint64                      │
//	│  40    8   polyVCountCount uint64                     │
//	│  48    8   polyIDCount    uint64                      │
//	│  56    8   vxCount        uint64                      │
//	│  64    8   vyCount        uint64                      │
//	│  72    8   polyBBoxCount  uint64                      │
//	│  80    8   reserved       uint64                      │
//	│  88    8   _pad1          uint64 (alignment to 16)    │
//	├───────────── Payload (back-to-back raw arrays) ───────┤
//	│  96  N1   rNode[]            sizeof(rNode) = 64 B      │
//	│  ?   N2   children[] uint32                          │
//	│  ?   N3   polyOff[]  uint32                          │
//	│  ?   N4   polyVCount[] uint16                        │
//	│  ?   N5   polyID[]   uint32                          │
//	│  ?   N6   vx[]       int32                           │
//	│  ?   N7   vy[]       int32                           │
//	│  ?   N8   polyBBoxes[] bbox (16 B each)              │
//	└──────────────────────────────────────────────────────┘
//
// Endianness: native. Files are NOT portable across
// architectures; the flag bit 0 records this. We only target
// little-endian (x86-64 / ARM64 in LE configuration).
//
// Alignment: header is 96 B (16-byte aligned), so the
// payload starts at a 16-byte boundary. rNode is 64 B
// (1 cache line), so the entire payload is naturally aligned
// for both 4- and 8-byte element types. bbox is 16 B
// (4×int32) and is dense, so the polyBBoxes stream stays
// 16-byte aligned.

// magic is the 4-byte file signature.
var magic = [4]byte{'G', 'C', 'D', 'R'}

// formatVersion is bumped on any incompatible change.
//
//	v1: original layout (no polyBBoxCount, no polyBBoxes).
//	v2: added per-polygon bbox pre-filter (this branch).
const formatVersion uint32 = 2

// headerSize is the on-disk size of the header.
const headerSize = 96

// nativeEndianFlag: bit 0 set means little-endian (our only
// supported platform). Reads reject other values.
const nativeEndianFlag uint32 = 1

// -----------------------------------------------------------------------------
// Header struct (mirrors the layout above; do not change order).
// -----------------------------------------------------------------------------

type fileHeader struct {
	Magic           [4]byte
	Version         uint32
	Flags           uint32
	_pad0           uint32
	NodesCount      uint64
	ChildrenCount   uint64
	PolyOffCount    uint64
	PolyVCountCount uint64
	PolyIDCount     uint64
	VxCount         uint64
	VyCount         uint64
	PolyBBoxCount   uint64
	Reserved        uint64
	_pad1           uint64
}

// encodeHeader writes the header into the first headerSize bytes
// of buf. Panics if buf is too small.
func encodeHeader(h *fileHeader, buf []byte) {
	if len(buf) < headerSize {
		panic("encodeHeader: buffer too small")
	}
	binary.LittleEndian.PutUint32(buf[4:8], h.Version)
	binary.LittleEndian.PutUint32(buf[8:12], h.Flags)
	binary.LittleEndian.PutUint32(buf[12:16], h._pad0)
	binary.LittleEndian.PutUint64(buf[16:24], h.NodesCount)
	binary.LittleEndian.PutUint64(buf[24:32], h.ChildrenCount)
	binary.LittleEndian.PutUint64(buf[32:40], h.PolyOffCount)
	binary.LittleEndian.PutUint64(buf[40:48], h.PolyVCountCount)
	binary.LittleEndian.PutUint64(buf[48:56], h.PolyIDCount)
	binary.LittleEndian.PutUint64(buf[56:64], h.VxCount)
	binary.LittleEndian.PutUint64(buf[64:72], h.VyCount)
	binary.LittleEndian.PutUint64(buf[72:80], h.PolyBBoxCount)
	binary.LittleEndian.PutUint64(buf[80:88], h.Reserved)
	binary.LittleEndian.PutUint64(buf[88:96], h._pad1)
	copy(buf[0:4], h.Magic[:])
}

// decodeHeaderZeroCopy is identical to decodeHeader but
// reads directly from a pointer into an mmap'd region,
// avoiding any intermediate buffer. The pointer must
// reference at least headerSize bytes of readable memory.
func decodeHeaderZeroCopy(p unsafe.Pointer) (fileHeader, error) {
	var h fileHeader
	// Project the pointer as a []byte view of length headerSize
	// without copying. unsafe.Slice creates a slice header
	// that aliases the mmap region.
	buf := unsafe.Slice((*byte)(p), headerSize)
	if !bytes.Equal(buf[0:4], magic[:]) {
		return h, fmt.Errorf("invalid magic: got %v, want %v", buf[0:4], magic)
	}
	h.Magic = magic
	h.Version = binary.LittleEndian.Uint32(buf[4:8])
	h.Flags = binary.LittleEndian.Uint32(buf[8:12])
	if h.Version != formatVersion {
		return h, fmt.Errorf("unsupported version: got %d, want %d", h.Version, formatVersion)
	}
	if h.Flags&nativeEndianFlag == 0 {
		return h, fmt.Errorf("non-native endian not supported")
	}
	h.NodesCount = binary.LittleEndian.Uint64(buf[16:24])
	h.ChildrenCount = binary.LittleEndian.Uint64(buf[24:32])
	h.PolyOffCount = binary.LittleEndian.Uint64(buf[32:40])
	h.PolyVCountCount = binary.LittleEndian.Uint64(buf[40:48])
	h.PolyIDCount = binary.LittleEndian.Uint64(buf[48:56])
	h.VxCount = binary.LittleEndian.Uint64(buf[56:64])
	h.VyCount = binary.LittleEndian.Uint64(buf[64:72])
	h.PolyBBoxCount = binary.LittleEndian.Uint64(buf[72:80])
	h.Reserved = binary.LittleEndian.Uint64(buf[80:88])
	h._pad1 = binary.LittleEndian.Uint64(buf[88:96])
	return h, nil
}

// -----------------------------------------------------------------------------
// Save — write a Tree to disk in a zero-copy-friendly layout.
// -----------------------------------------------------------------------------

// Save writes the Tree to path. The file is fully replaced.
// Memory layout: header, then raw bytes of each Tree slice in
// declared order. Endianness is the host's native byte order.
func (t *Tree) Save(path string) error {
	if t == nil {
		return errors.New("Save: nil tree")
	}

	// Compute the payload layout. We must know exactly how
	// many bytes each slice will contribute to keep the
	// header counts honest.
	rNodeSize := int(unsafe.Sizeof(rNode{}))
	bboxSize := int(unsafe.Sizeof(bbox{}))
	payloadSize := rNodeSize*len(t.nodes) +
		4*len(t.children) +
		4*len(t.polyOff) +
		2*len(t.polyVCount) +
		4*len(t.polyID) +
		4*len(t.vx) +
		4*len(t.vy) +
		bboxSize*len(t.polyBBoxes)

	hdr := fileHeader{
		Magic:           magic,
		Version:         formatVersion,
		Flags:           nativeEndianFlag,
		NodesCount:      uint64(len(t.nodes)),
		ChildrenCount:   uint64(len(t.children)),
		PolyOffCount:    uint64(len(t.polyOff)),
		PolyVCountCount: uint64(len(t.polyVCount)),
		PolyIDCount:     uint64(len(t.polyID)),
		VxCount:         uint64(len(t.vx)),
		VyCount:         uint64(len(t.vy)),
		PolyBBoxCount:   uint64(len(t.polyBBoxes)),
	}

	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %q: %w", path, err)
	}
	// Pre-allocate the file so mmap (later) doesn't see a
	// sparse page. Then write the header at offset 0.
	if err := f.Truncate(int64(headerSize + payloadSize)); err != nil {
		_ = f.Close()
		return fmt.Errorf("truncate: %w", err)
	}

	headerBuf := make([]byte, headerSize)
	encodeHeader(&hdr, headerBuf)
	if _, err := f.WriteAt(headerBuf, 0); err != nil {
		_ = f.Close()
		return fmt.Errorf("write header: %w", err)
	}

	// Helper: write a typed slice as raw bytes at the next
	// file offset. unsafe.Slice + reflect.SliceHeader is the
	// canonical Go-1.x pattern; on Go 1.17+ we use unsafe.
	writeSlice := func(offset int64, ptr unsafe.Pointer, byteLen int) (int64, error) {
		// Build a []byte view of the typed slice without
		// copying. Slice header has (data, len, cap).
		bb := unsafe.Slice((*byte)(ptr), byteLen)
		if _, err := f.WriteAt(bb, offset); err != nil {
			return offset, fmt.Errorf("write payload: %w", err)
		}
		return offset + int64(byteLen), nil
	}

	off := int64(headerSize)

	var err2 error
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.nodes)), rNodeSize*len(t.nodes))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.children)), 4*len(t.children))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.polyOff)), 4*len(t.polyOff))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.polyVCount)), 2*len(t.polyVCount))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.polyID)), 4*len(t.polyID))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.vx)), 4*len(t.vx))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	off, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.vy)), 4*len(t.vy))
	if err2 != nil {
		_ = f.Close()
		return err2
	}
	// Last slice: discard the offset to keep the linter
	// (ineffassign) quiet; the file has been fully written.
	if _, err2 = writeSlice(off, unsafe.Pointer(unsafe.SliceData(t.polyBBoxes)), bboxSize*len(t.polyBBoxes)); err2 != nil {
		_ = f.Close()
		return err2
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("fsync: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	_ = reflect.ValueOf // keep reflect import alive on Go versions
	return nil
}

// -----------------------------------------------------------------------------
// LoadMmap — zero-copy mmap-backed Tree.
// -----------------------------------------------------------------------------

// mmapBackend holds the OS resources backing a mmap-loaded Tree.
// Closed by Tree.Close.
type mmapBackend struct {
	data   []byte // the raw mmap'd memory
	fd     int    // open file descriptor
	length int    // file length (== len(data))
}

// Close releases the OS resources.
func (m *mmapBackend) Close() error {
	if m == nil {
		return nil
	}
	var err1, err2 error
	if m.data != nil {
		err1 = syscall.Munmap(m.data)
		m.data = nil
	}
	if m.fd >= 0 {
		err2 = syscall.Close(m.fd)
		m.fd = -1
	}
	if err1 != nil {
		return err1
	}
	return err2
}

// LoadMmap opens the file at path and memory-maps it read-only.
// The returned Tree's slices point DIRECTLY into the mmap'd
// region — no element copy, no per-element allocation. The
// number of Go heap allocations is O(1) (the *Tree, the
// mmapBackend, plus the small header decode buffer).
//
// The returned Tree must be Close()'d to release the mmap.
func LoadMmap(path string) (*Tree, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}

	var st syscall.Stat_t
	if err = syscall.Fstat(fd, &st); err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("fstat: %w", err)
	}
	if st.Size < int64(headerSize) {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("file too small: %d bytes", st.Size)
	}

	data, err := syscall.Mmap(
		fd,
		0,
		int(st.Size),
		syscall.PROT_READ,
		syscall.MAP_SHARED,
	)
	if err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("mmap: %w", err)
	}

	be := &mmapBackend{
		data:   data,
		fd:     fd,
		length: int(st.Size),
	}

	t, err := decodeMmap(be)
	if err != nil {
		_ = be.Close()
		return nil, err
	}
	t.backend = be
	return t, nil
}

// decodeMmap parses the mmap region into a *Tree. The Tree's
// slices are windowed onto the mmap — no per-element copy.
func decodeMmap(be *mmapBackend) (*Tree, error) {
	mmapStart := unsafe.Pointer(&be.data[0])
	hdr, err := decodeHeaderZeroCopy(mmapStart)
	if err != nil {
		return nil, fmt.Errorf("decode header: %w", err)
	}

	// Sanity-check the payload size against the on-disk length.
	rNodeSize := int(unsafe.Sizeof(rNode{}))
	bboxSize := int(unsafe.Sizeof(bbox{}))
	payloadSize := rNodeSize*int(hdr.NodesCount) +
		4*int(hdr.ChildrenCount) +
		4*int(hdr.PolyOffCount) +
		2*int(hdr.PolyVCountCount) +
		4*int(hdr.PolyIDCount) +
		4*int(hdr.VxCount) +
		4*int(hdr.VyCount) +
		bboxSize*int(hdr.PolyBBoxCount)
	if headerSize+payloadSize > be.length {
		return nil, fmt.Errorf("file truncated: need %d, have %d",
			headerSize+payloadSize, be.length)
	}

	// Sanity-check: the parallel polyMeta arrays and the
	// polyBBoxes array must agree in length, otherwise
	// Lookup would index out of bounds.
	if int(hdr.PolyOffCount) != int(hdr.PolyBBoxCount) ||
		int(hdr.PolyVCountCount) != int(hdr.PolyBBoxCount) ||
		int(hdr.PolyIDCount) != int(hdr.PolyBBoxCount) {
		return nil, fmt.Errorf("poly meta length mismatch: off=%d vCount=%d id=%d bbox=%d",
			hdr.PolyOffCount, hdr.PolyVCountCount, hdr.PolyIDCount, hdr.PolyBBoxCount)
	}

	// Compute offsets to each section within the mmap region.
	type section struct {
		offset int
		count  int
		esz    int
	}
	rNodeSec := section{offset: headerSize, count: int(hdr.NodesCount), esz: rNodeSize}
	childSec := section{offset: rNodeSec.offset + rNodeSec.count*rNodeSec.esz,
		count: int(hdr.ChildrenCount), esz: 4}
	offSec := section{offset: childSec.offset + childSec.count*childSec.esz,
		count: int(hdr.PolyOffCount), esz: 4}
	vCntSec := section{offset: offSec.offset + offSec.count*offSec.esz,
		count: int(hdr.PolyVCountCount), esz: 2}
	idSec := section{offset: vCntSec.offset + vCntSec.count*vCntSec.esz,
		count: int(hdr.PolyIDCount), esz: 4}
	vxSec := section{offset: idSec.offset + idSec.count*idSec.esz,
		count: int(hdr.VxCount), esz: 4}
	vySec := section{offset: vxSec.offset + vxSec.count*vxSec.esz,
		count: int(hdr.VyCount), esz: 4}
	bboxSec := section{offset: vySec.offset + vySec.count*vySec.esz,
		count: int(hdr.PolyBBoxCount), esz: bboxSize}

	// mmapData points at the start of the mmap region.
	mmapData := unsafe.Pointer(&be.data[0])

	t := &Tree{}

	// Each unsafe.Slice projects a typed view onto a region
	// of the mmap. The base pointer is offset by the section
	// start; the length is the element count from the header.
	project := func(s section) unsafe.Pointer {
		return unsafe.Add(mmapData, s.offset)
	}

	_ = project

	t.nodes = unsafe.Slice((*rNode)(unsafe.Add(mmapData, rNodeSec.offset)), rNodeSec.count)
	t.children = unsafe.Slice((*uint32)(unsafe.Add(mmapData, childSec.offset)), childSec.count)
	t.polyOff = unsafe.Slice((*uint32)(unsafe.Add(mmapData, offSec.offset)), offSec.count)
	t.polyVCount = unsafe.Slice((*uint16)(unsafe.Add(mmapData, vCntSec.offset)), vCntSec.count)
	t.polyID = unsafe.Slice((*uint32)(unsafe.Add(mmapData, idSec.offset)), idSec.count)
	t.vx = unsafe.Slice((*int32)(unsafe.Add(mmapData, vxSec.offset)), vxSec.count)
	t.vy = unsafe.Slice((*int32)(unsafe.Add(mmapData, vySec.offset)), vySec.count)
	t.polyBBoxes = unsafe.Slice((*bbox)(unsafe.Add(mmapData, bboxSec.offset)), bboxSec.count)

	return t, nil
}
