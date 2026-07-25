# Binary file format

The geocoder engine reads a single binary file (the "`.bin`") that
contains a packed R-Tree plus the polygon data it indexes. This
document describes the layout byte-for-byte. It is the reference
whenever the source code and the documentation disagree.

## Overview

The file has two parts: a fixed-size **header** (96 bytes) and a
**payload** that consists of eight back-to-back typed arrays. The
arrays are stored as raw bytes, in the host's native byte order, with
no per-element framing.

```text
+--- 96 B header ---+- 8 raw arrays (back-to-back) -----------+
| magic, version,   | rNode[]        64 B × NodesCount       |
| flags, counts      | children[]       4 B × ChildrenCount    |
|                    | polyOff[]        4 B × PolyOffCount     |
|                    | polyVCount[]     2 B × PolyVCountCount  |
|                    | polyID[]         4 B × PolyIDCount      |
|                    | vx[]             4 B × VxCount          |
|                    | vy[]             4 B × VyCount          |
|                    | polyBBoxes[]    16 B × PolyBBoxCount   |
+--------------------+---------------------------------------+
```

Element counts in the header let the reader size-check the file and
locate each section without external metadata.

## Versioning

The header carries a version number. The reader rejects any version it
does not know. Today the file ships only one version:

| Version | Description                                           |
| ------- | ----------------------------------------------------- |
| 2       | Adds the `polyBBoxCount` field and the `polyBBoxes[]` section. This is the only version the engine currently understands. |

The engine source defines this as the constant `formatVersion`. There
is no migration from earlier versions: v1 files cannot be loaded by
the v2 reader and must be rebuilt with the matching `cmd/builder`.

## Byte order

All multi-byte fields are stored in **little-endian**. The header
flags word records this:

```text
bit 0  = 1   little-endian (native)
bit 0  = 0   big-endian (rejected by the reader)
```

The engine is built for x86-64 and ARM64-LE, both of which are
little-endian, so the flag is always set on a supported platform. A
file generated on a big-endian host will fail with "non-native
endian not supported".

<!-- prettier-ignore -->
> [!WARNING]
> Files are not portable across CPU architectures. If you generate
> the `.bin` on an x86-64 host, you must serve it from an x86-64
> host. Generate on the same architecture that will load it.

## Header layout

The header is 96 bytes, organised as twelve little-endian 32-bit
words followed by three 64-bit words. The total is therefore 96
bytes; the size is also a constant in the source (`headerSize`).

| Offset | Size | Field           | Description                                          |
| ------ | ---- | --------------- | ---------------------------------------------------- |
| 0      | 4    | `magic`         | Always `'G','C','D','R'` (0x47434452).              |
| 4      | 4    | `version`       | File format version, currently `2`.                  |
| 8      | 4    | `flags`         | Bit 0 set if little-endian.                          |
| 12     | 4    | `_pad0`         | Reserved; always zero.                               |
| 16     | 8    | `nodesCount`    | Number of `rNode` records in the payload.            |
| 24     | 8    | `childrenCount` | Number of `uint32` child indices.                   |
| 32     | 8    | `polyOffCount`  | Number of `uint32` per-polygon vertex offsets.        |
| 40     | 8    | `polyVCountCount` | Number of `uint16` per-polygon vertex counts.      |
| 48     | 8    | `polyIDCount`   | Number of `uint32` per-polygon IDs.                  |
| 56     | 8    | `vxCount`       | Number of `int32` projected longitude entries.       |
| 64     | 8    | `vyCount`       | Number of `int32` projected latitude entries.        |
| 72     | 8    | `polyBBoxCount` | Number of `bbox` records (16 B each).               |
| 80     | 8    | `reserved`      | Reserved; always zero.                               |
| 88     | 8    | `_pad1`         | Reserved; brings the header to a 16-byte boundary.   |

The counts are not strictly necessary: each payload section could be
derived from the others. They are kept so that the reader can size
the file independently of section layout, and so that v1 files
(which lack `polyBBoxCount`) fail the version check before the reader
tries to interpret them.

The reader validates two invariants after parsing the header:

1. The total payload size implied by the counts does not exceed the
   file length. This catches truncated or corrupted files before the
   reader projects a slice past the end of the mmap region.
2. `polyOffCount == polyVCountCount == polyIDCount == polyBBoxCount`.
   These four arrays are parallel; a mismatch is a fatal corruption.

## Payload sections

The eight sections are written back-to-back, with no padding between
them. Their offsets can therefore be computed from the header counts.

### 1. `rNode[]` (64 bytes each)

A node in the packed R-Tree. The struct is dense and exactly 64
bytes (one cache line on x86-64). The layout is:

| Offset | Size | Field          | Description                                       |
| ------ | ---- | -------------- | ------------------------------------------------- |
| 0      | 4    | `minX` `int32` | Bounding box, projected Mercator units.          |
| 4      | 4    | `minY` `int32` |                                                   |
| 8      | 4    | `maxX` `int32` |                                                   |
| 12     | 4    | `maxY` `int32` |                                                   |
| 16     | 4    | `childOff` `uint32` | Offset into the `children[]` array.            |
| 20     | 2    | `childCount` `uint16` | Number of children this node has.             |
| 22     | 1    | `isLeaf` `bool` | If true, this node owns polygons, not nodes.    |
| 23     | 1    | `_pad0` `byte`  |                                                   |
| 24     | 4    | `hilbert` `uint32` | Hilbert value of the leftmost leaf descendant. |
| 28     | 4    | `_pad1` `uint32` |                                                   |
| 32     | 32   | `padding` `[32]byte` | Trailing padding to fill the cache line.    |

The exact size is asserted by `TestRNodeCacheLineSize`. Any future
field reordering must update that test.

The internal nodes come first in the array (indices 0..N-K-1) and
the leaves come last. The single root node is at index `N-1`. This
means `Lookup` can start the descent by jumping straight to
`t.nodes[len(t.nodes)-1]`.

### 2. `children[]` (`uint32`, 4 bytes each)

A flat array of child indices. The meaning of an entry depends on
the parent:

- If `parent.isLeaf == false`, the entry is an index into `rNode[]`
  pointing at the child node.
- If `parent.isLeaf == true`, the entry is an index into the
  parallel poly-meta arrays (`polyOff[]`, `polyVCount[]`, `polyID[]`,
  and `polyBBoxes[]`).

For a leaf node, the children are not necessarily unique. If the
builder puts two polygons in the same leaf, they share the leaf's
children slots but have distinct `polyOff[]` ranges. There is no
ambiguity because `Lookup` walks the children in order and stops at
the first hit.

### 3. `polyOff[]` (`uint32`, 4 bytes each)

For polygon `i`, the byte offset of its first vertex into `vx[]` and
`vy[]`. The polygon occupies `vx[polyOff[i] .. polyOff[i]+polyVCount[i])`
and the same range in `vy[]`.

### 4. `polyVCount[]` (`uint16`, 2 bytes each)

For polygon `i`, the number of vertices. Together with `polyOff[]`,
this defines the polygon's range in the SoA arrays.

### 5. `polyID[]` (`uint32`, 4 bytes each)

For polygon `i`, the user-supplied ID returned by `Lookup` on a hit.
The builder assigns sequential IDs starting at 1 when the GeoJSON
source does not provide one. Natural Earth ships `ISO_N3`, which
matches this field.

### 6. `vx[]` (`int32`, 4 bytes each)

Projected longitude of every vertex of every polygon, in Web Mercator
units. The range is `±2^30`, giving roughly 4 cm of ground resolution
at the equator. Vertices are stored back-to-back; one polygon's
vertices occupy a contiguous range of `polyVCount[i]` entries, and
the next polygon starts at `polyOff[i+1]`.

### 7. `vy[]` (`int32`, 4 bytes each)

Projected latitude of every vertex, parallel to `vx[]`. The latitude
is clipped to `±85.05113°` (the standard Web Mercator limit) and then
scaled by `sin(latitude)` rather than by the linear Web Mercator
formula, so the projection is non-uniform but bounded.

### 8. `polyBBoxes[]` (16 bytes each)

Per-polygon axis-aligned bounding box in the same int32 Mercator
units as `vx[]` and `vy[]`. The layout is dense:

| Offset | Size | Field          |
| ------ | ---- | -------------- |
| 0      | 4    | `minX` `int32` |
| 4      | 4    | `minY` `int32` |
| 8      | 4    | `maxX` `int32` |
| 12     | 4    | `maxY` `int32` |

This is exactly one cache line on x86-64. `Lookup` loads it as a
single 16-byte read and rejects polygons whose bbox does not contain
the query point before paying for `PNPOLY`.

The four parallel arrays `polyOff[]`, `polyVCount[]`, `polyID[]`, and
`polyBBoxes[]` must agree in length. The reader asserts this at load
time.

## Generating the file

The only tool that produces a `.bin` file is `cmd/builder`. It is
invoked as:

```bash
go run ./cmd/builder \
  --input  countries.geojson \
  --output countries.bin \
  --tolerance 0.005
```

See [`docs/cli-builder.md`](cli-builder.md) for the rest of the
CLI surface.

## Versioning and compatibility

The engine rejects files whose `version` does not match `formatVersion`.
The check happens before any payload byte is read, so the engine
never partially loads an incompatible file.

If you change the layout in a backwards-incompatible way:

1. Bump `formatVersion` in `internal/index/mmap.go`.
2. Update this document.
3. Update `decodeHeaderZeroCopy` and the size check in `decodeMmap`.
4. Provide a migration if at all feasible, or document a rebuild
   procedure.

If the change is backwards-compatible (a new section appended at
the end, for example), you do not need to bump the version.

## Reading the file

The reader path is in `internal/index/`:

1. `cmd/geocoder` calls `syscall.Open(path, O_RDONLY, 0)`.
2. `syscall.Fstat(fd, &st)` gives the file size.
3. `syscall.Mmap(fd, 0, int(st.Size), syscall.PROT_READ, syscall.MAP_SHARED)`
   maps the file into the process address space.
4. `decodeMmap(be)` parses the header from the first 96 bytes, then
   uses `unsafe.Slice` to project typed views onto the rest of the
   mmap region. No element is copied.
5. The returned `*Tree` has its `backend` field set so that `Close`
   can later `Munmap` the region.

`Lookup` reads directly from these slices. The kernel pages in the
relevant sections of the file on demand and pages them out under
memory pressure.

## Worked example

The Natural Earth admin-0 dataset at tolerance `0.005` produces a
`.bin` file with approximately the following header counts:

| Field         | Approximate value |
| ------------- | ----------------- |
| `nodesCount`  | 1 111             |
| `childrenCount` | 4 289           |
| `polyOffCount` | 4 289             |
| `polyVCountCount` | 4 289          |
| `polyIDCount` | 4 289              |
| `vxCount`     | 283 102           |
| `vyCount`     | 283 102           |
| `polyBBoxCount` | 4 289           |

Total file size is approximately 2.4 MB.

## Next steps

- [Architecture overview](architecture.md) explains why this layout
  is the way it is.
- [Performance notes](performance.md) shows how this layout affects
  cache behaviour and lookup throughput.