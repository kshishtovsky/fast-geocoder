# Architecture

This document describes the package layout of the geocoder engine, the
two-phase deployment model, and the design choices that follow from the
target workload.

## Two-phase model

The engine is built around a clear separation between **offline indexing**
and **online serving**. The two phases run as separate processes and
communicate only through the binary `.bin` file.

```text
   OFFLINE (one shot)                  ONLINE (long-running)
   --------------------                --------------------------
   GeoJSON file              --build-->   .bin file --mmap--> Tree
                                                           (in-memory)
                                                           Lookup()
                                                            |
                                                            v
                                                       polygon_id
```

The offline phase runs `cmd/builder` once per source dataset. The online
phase runs `cmd/geocoder`, which only ever **reads** the `.bin` file. This
separation buys three properties:

1. **Fast startup.** `LoadMmap` returns in tens of microseconds because
   the kernel pages the file on demand, not eagerly.
2. **Read-only at runtime.** The server process never writes to the
   index, so no locking is needed for concurrent readers.
3. **Reproducible builds.** Indexing is a separate step you can audit,
   version, and roll back without redeploying the server.

## Package layout

```text
api/geocoder/         Protobuf contract (geocoder.proto) and the
                      generated Go bindings. The .proto file is the
                      source of truth for the wire format; the
                      generated .pb.go files are committed so the
                      module builds without protoc installed.

cmd/builder/          Offline CLI. Reads GeoJSON, simplifies, builds
                      the R-Tree, writes the .bin file. Allocations
                      are allowed here.

cmd/geocoder/         Online binary. Loads the .bin via mmap and
                      serves HTTP and gRPC. Hot path: zero allocations.

internal/geometry/     Point, BoundingBox, Haversine. Small helpers
                      used by tests and the index. Has no dependency
                      on the rest of the engine.

internal/simplify/    Douglas-Peucker line simplification. Operates
                      on a small ad-hoc Point type in degrees so it
                      does not import the geometry package or any
                      int32 projection.

internal/geojson/     FeatureCollection decoder. Returns []Polygon
                      with separate rings flattened. Builds the
                      bridge between WGS-84 degrees (GeoJSON) and
                      the engine's int32 Mercator projection.

internal/index/       The engine. Contains:
                        - Web Mercator projection (lat/lon -> int32)
                        - 16-bit Hilbert curve for spatial ordering
                        - Packed R-Tree construction (fanout = 10)
                        - Per-polygon bbox pre-filter
                        - Franklin's PNPOLY ray-cast
                        - Binary file format v2 (96-byte header,
                          eight payload sections)
                        - mmap-backed loader (LoadMmap)

internal/server/http/  HTTP/JSON handler. Wraps a Tree and exposes
                      GET /lookup?lat=...&lon=... plus GET /healthz.
                      Uses sync.Pool for the response struct.

internal/server/grpc/  gRPC handler. Implements GeocoderServer by
                      delegating Lookup to the same Tree as the HTTP
                      handler.

scripts/               Operator-facing scripts. Currently just
                      scripts/e2e_benchmark.sh, which downloads
                      Natural Earth, runs cmd/builder, and reports
                      file sizes and statistics.
```

## Data flow

### Building an index

1. **`cmd/builder`** parses command-line flags and calls
   `geojson.Read(inputPath)`.
2. **`internal/geojson`** decodes the FeatureCollection using
   `encoding/json`. Polygons and MultiPolygons are extracted. Inner rings
   (holes) are flattened into separate polygons with the same ID as
   the surrounding MultiPolygon. Polygon IDs come from `ISO_N3` if
   present, falling back to a sequential counter for unlabelled
   features.
3. **`internal/geojson.SimplifyPolygons`** runs
   `internal/simplify.Simplify` on every ring, in degrees, before the
   projection. The tolerance defaults to `0.001` degrees (about
   111 m on the equator).
4. **`internal/index.Build`** is called with the simplified polygons.
   Inside, the rings are projected to int32 Mercator units, polygon
   bboxes are computed, and the Hilbert curve sorts the polygons
   spatially. The packed R-Tree is then built bottom-up.
5. **`cmd/builder`** calls `tree.Save(outputPath)`, which writes the
   header and the eight payload sections to the file.

### Serving queries

1. **`cmd/geocoder`** parses flags, opens the file via `syscall.Open`,
   stats it, and calls `syscall.Mmap` with `PROT_READ, MAP_SHARED`.
2. **`internal/index.decodeMmap`** validates the header and uses
   `unsafe.Slice` to project typed views of the mmap region onto
   `Tree.nodes`, `Tree.children`, `Tree.vx`, `Tree.vy`, and the four
   parallel `polyMeta` slices. No element copy is performed.
3. The HTTP and gRPC servers start on their respective listeners in
   goroutines. Both servers share the same `Tree` and call `Lookup`
   concurrently. Lookup is read-only and safe to call from multiple
   goroutines without synchronization.
4. A `Lookup(lat, lon)` call projects the coordinates, then walks
   the R-Tree recursively, descending into children sorted by bbox
   area (smallest, most specific, first). For each polygon in a leaf,
   a 16-byte bbox check rejects polygons whose AABB does not contain
   the point. Surviving polygons are tested with `PNPOLY`.
5. On `SIGINT` or `SIGTERM`, both servers shut down: `http.Server.Shutdown`
   drains in-flight HTTP requests, `grpc.Server.GracefulStop` blocks
   until outstanding RPCs complete, and `tree.Close()` unmaps the file.

## Design choices and their rationale

### int32 Mercator projection

Web Mercator is the de-facto projection for web maps. By projecting to
`int32` (range `±2^30`, about ±1 073 million units), the engine
shrinks vertices from 8 bytes each (float64) to 4 bytes each, halves
the SoA stream size, and lets `PNPOLY` operate on 32-bit signed
arithmetic. The Mercator clip is `±85.05113°` latitude (the standard
Web Mercator limit), which is the only data the engine cannot index.

The projection is non-linear in latitude. Distances at high latitudes
are stretched, but lookup correctness is preserved because all
vertices are projected consistently. `Lookup` takes input in WGS-84
degrees and runs the same projection as `Build`, so the input
coordinate space matches the indexed coordinate space.

### Packed Hilbert R-Tree over an R\*-Tree

A packed R-Tree (built once, never modified) is the standard spatial
index for read-only workloads. The Hilbert curve sorts the polygons
spatially before packing, which dramatically improves locality:
geographically close polygons end up in close nodes, so the
traversal cache stays warm. The fanout is fixed at 10, which gives a
depth of 4 for 10 000 polygons and 6 for one million polygons.

### SoA vertex layout

Vertices are stored in two parallel `int32` slices rather than a
slice of structs. `PNPOLY`'s hot loop streams one axis at a time,
which lets each iteration touch a contiguous cache line. A struct of
arrays layout would force interleaved loads (`vx[i]`, `vy[i]`, `vx[i+1]`,
`vy[i+1]`) and waste half of each cache line on the unneeded axis.

### Per-polygon bbox pre-filter

`PNPOLY` is `O(n)` per polygon in the number of vertices. On real
data (Natural Earth), polygons average 65 vertices and some exceed
1 000. The earlier version of the engine called `PNPOLY` for every
polygon in a leaf whose leaf-bbox contained the point, which on
4 289 polygons cost roughly 88 µs per lookup and pushed `PNPOLY` to
89% of the CPU profile.

Storing a 16-byte bbox per polygon lets the engine skip the ray-cast
for any polygon whose bbox does not contain the point. The check is
four integer comparisons and is cheap enough that the leaf-level
work becomes dominated by the memory loads themselves. The result is
a 9.6× speedup on the real dataset. The binary format version was
bumped from 1 to 2 to make the change.

### Native endian, versioned format

The binary format is documented in [`docs/file-format.md`](file-format.md)
and versioned through a constant in the header. There are exactly two
versions today: v1 (the original layout) and v2 (which adds the
`polyBBoxes` section). Older files fail the version check at load
time and produce a clear error. New layouts must bump the version
and add a migration path.

The format uses the host's native byte order. This makes the file
non-portable across CPU architectures, but it eliminates a
byte-swap pass on every read. On x86-64 and ARM64-LE (the only
architectures the engine targets today), this is the same as little
endian. Big-endian hosts must regenerate the file.

### mmap over `read()` + `parse()`

A naive loader would `read()` the file into a Go-owned buffer and
build the `Tree` from it. That involves a full copy through the
kernel and through user space, and adds memory pressure proportional
to the file size. `mmap` instead maps the file pages directly into
the process address space. The kernel pages in on demand and pages
out under memory pressure. The Go slices that `Lookup` reads are
backed by those pages; no element copy ever happens.

`LoadMmap` on a 2.4 MB file (Natural Earth) returns in 28 µs.
The first `Lookup` after that takes the page-fault cost; subsequent
lookups stay at the steady-state 9 µs.

## What is intentionally not here

These are deliberate omissions, not oversights:

- **Spatial join.** "Which polygons overlap polygon X" is a separate
  query and would need a different data structure.
- **Range queries.** "All polygons whose bbox contains point P" is
  what the tree already gives you, exposed through a different API.
- **CRUD.** The engine is read-only. Mutation means rebuilding.
- **Wire compatibility across endianness.** Documented limitation.
- **TLS.** Run behind a reverse proxy. Adding it would mean depending
  on `crypto/tls` and `google.golang.org/grpc/credentials` for
  something the operator can configure in nginx.

## Next steps

- Read [Binary file format](file-format.md) for the on-disk layout.
- Read [Performance notes](performance.md) for the benchmark
  methodology and the CPU profile that justified the bbox pre-filter.
- Read [Server API](server.md) for the HTTP and gRPC surface.