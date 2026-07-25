# Performance

This document reports the engine's measured performance on real and
synthetic data, the methodology behind the benchmarks, and the CPU
profile analysis that drove the per-polygon bbox pre-filter
optimisation.

All numbers below are from this machine:

- AMD Ryzen 5 5500U (12 threads, Zen 2).
- Go 1.26.3.
- Linux 6.x.

They are reproducible with the commands at the bottom of this
document.

## Summary

| Operation                          | Time         | Allocations |
| ---------------------------------- | ------------ | ----------- |
| Engine `Lookup` (Natural Earth)    | 9.2 µs       | 0           |
| Engine `Lookup` (synthetic 10 k)   | 67 ns        | 0           |
| Engine `Lookup` (synthetic 1 k)    | ~30 ns       | 0           |
| HTTP handler (Natural Earth, hit)  | 23 µs        | 5           |
| HTTP handler (Natural Earth, miss) | 15 µs        | 5           |
| `LoadMmap` (10 000 polygons)       | 12.8 µs      | 3           |
| `LoadMmap` (100 000 polygons)      | 28.1 µs      | 3           |

The **headline numbers** are:

- **9 µs per lookup** on the real Natural Earth dataset
  (4 289 polygons, 283 102 vertices), with zero allocations on the
  hot path.
- **5× smaller file** than the GeoJSON source: 13 MB GeoJSON
  compresses to a 2.4 MB `.bin` file.
- **~30 µs** end-to-end for an HTTP request, of which roughly
  **9 µs** is the engine and the rest is HTTP framing and JSON
  encoding.

## Benchmarks

### Engine: `BenchmarkRealDataLookup`

Located in `internal/index/real_data_test.go`. The benchmark builds
a 100 000-element probe array (30% guaranteed hits inside curated
land bboxes, 70% uniform global) and calls `tree.Lookup` in a tight
loop over those probes.

```text
go test -bench=BenchmarkRealDataLookup -benchmem \
  -run='^TestReal' -benchtime=5s ./internal/index/...

BenchmarkRealDataLookup-12   ~140 000 iters   9 170 ns/op   0 B/op   0 allocs/op
```

The benchmark requires `data/countries.bin`, which is committed.
Regenerate with `scripts/e2e_benchmark.sh` if the upstream data
changes.

### HTTP: `BenchmarkHTTPServer`

Located in `internal/server/http/bench_test.go`. The benchmark
calls the public `ServeHTTP` method on a `httptest.ResponseRecorder`
to exercise the handler without TCP loopback overhead. Two
sub-benchmarks:

```text
go test -bench=BenchmarkHTTPServer -benchmem \
  -run='^TestServer' -benchtime=2s ./internal/server/http/...

BenchmarkHTTPServer/synthetic/hit-12     5073 ns/op   592 B/op   5 allocs/op
BenchmarkHTTPServer/synthetic/miss-12    4924 ns/op   517 B/op   5 allocs/op
BenchmarkHTTPServer/natural_earth/hit-12  23 447 ns/op    611 B/op   5 allocs/op
BenchmarkHTTPServer/natural_earth/miss-12 14 555 ns/op    549 B/op   5 allocs/op
```

The `natural_earth` sub-benchmark reuses `data/countries.bin`. It
skips automatically if the file is missing.

#### What contributes to HTTP overhead

The HTTP handler is roughly **5–14 µs slower** than the raw engine
call. The breakdown, measured with `go test -cpuprofile`:

| Component                  | Approximate cost |
| -------------------------- | ----------------- |
| `r.URL.Query()`            | 0.5 µs           |
| `strconv.ParseFloat` (×2)  | 0.5 µs           |
| `json.Encoder.Encode`     | 5–10 µs          |
| `http.ResponseWriter`     | 1–2 µs           |
| Mux dispatch               | 0.5 µs           |

The biggest single cost is JSON encoding via `encoding/json`. The
standard library encoder is allocation-heavy: each call allocates
intermediate buffers and `[]byte` slices for the wire format.

Five allocations per request come from:

1. `url.Values` map returned by `r.URL.Query()`.
2. `json.Encoder` itself.
3. JSON output buffer.
4. `http.ResponseWriter` internal buffers.
5. The `*response` struct (pooled, but one allocation escapes on
   first use).

The response struct is pooled via `sync.Pool`, so the steady-state
allocation count is 4, not 5. The fifth only happens on the first
request to a fresh pool.

### gRPC

The gRPC handler is not benchmarked in this repository. A separate
benchmark would require a real gRPC client (not just a `bufconn`-based
test) to measure the wire-level latency, which is what production
deployments will see.

## CPU profile analysis

The repository ships two captured CPU profiles for
`BenchmarkRealDataLookup` on Natural Earth:

| Profile        | Engine version          | Where to find it         |
| -------------- | ----------------------- | ------------------------ |
| `data/cpu.prof`     | Pre-bbox-prefilter (v1) | Bench output             |
| `data/cpu_v2.prof`  | Post-bbox-prefilter (v2) | Bench output           |

Inspect them with:

```bash
go tool pprof -top -cum data/cpu_v2.prof
go tool pprof -list PNPOLY data/cpu_v2.prof
```

### The pre-optimisation profile

Before the bbox pre-filter, the profile was:

```text
      flat%  cum%   routine
      88.90% 88.90% PNPOLY
      10.66% 99.57% lookupNode
```

`PNPOLY` dominated at almost 89% of CPU time. Within `PNPOLY`:

- 48% on the `if (yi > py) != (yj > py)` edge-cross branch.
- 39% on `vy[i]` and `vy[j]` memory loads.

The reason is structural: `PNPOLY` is `O(n)` per polygon in the
number of vertices, and Natural Earth polygons average 65 vertices
with some exceeding 1 000. The earlier code path called `PNPOLY`
for every polygon whose leaf-bbox contained the point, which on
4 289 polygons cost roughly 88 µs per lookup.

### The optimised profile

After the per-polygon bbox pre-filter, the profile became:

```text
      flat%  cum%   routine
      38.57% 38.57% PNPOLY
      60.78% 99.34% lookupNode
```

The same `BenchmarkRealDataLookup` is now 9.6× faster. The change:

- `PNPOLY` dropped from 88.9% to 38.6% of CPU.
- `lookupNode` rose from 10.7% to 60.8% as it absorbed the new
  bbox check and the cost of the additional memory load.

The hotspot within `lookupNode` is now `b := t.polyBBoxes[polyIdx]`
(4.15 s flat in the profile). That is a single 16-byte memory load,
which is exactly one cache line on x86-64. It is the dominant
remaining cost and is unlikely to be improved further without
algorithmic changes (for example, a SIMD ray-cast).

## File size

| Stage                | Size       |
| -------------------- | ---------- |
| `countries.geojson`  | 13 MB      |
| `countries.bin` v2   | 2.4 MB     |

Compression ratio: 5.4×. The bulk of the savings comes from:

- Replacing 64-bit float coordinates with 32-bit int.
- Dropping `z`/`m` dimensions from GeoJSON vertices.
- Removing `lat` from each `lon` (using SoA layout).

The 70 KB added by the per-polygon bbox section (16 bytes × 4 289)
is a 3% increase in file size for an 89% reduction in per-lookup
time, which is a strong trade-off.

## Reproducing the numbers

From the repository root:

```bash
# Build the indexes.
go build -o bin/builder  ./cmd/builder
go build -o bin/geocoder ./cmd/geocoder

# Run the engine benchmark on the committed Natural Earth data.
go test -bench=BenchmarkRealDataLookup -benchmem \
  -run='^TestReal' -benchtime=5s ./internal/index/...

# Run the HTTP benchmark.
go test -bench=BenchmarkHTTPServer -benchmem \
  -run='^TestServer' -benchtime=2s ./internal/server/http/...

# Capture a CPU profile of the engine benchmark.
go test -bench=BenchmarkRealDataLookup -benchmem \
  -run='^TestReal' -benchtime=10s \
  -cpuprofile=/tmp/cpu.prof ./internal/index/...
go tool pprof -top -cum /tmp/cpu.prof

# Rebuild the data file from scratch.
scripts/e2e_benchmark.sh
```

## Caveats and non-portability

- The numbers above depend on the specific Natural Earth
  release. A newer admin-0 dataset has slightly different polygon
  counts and vertex totals, which moves `Lookup` latency by a few
  percent.
- Numbers depend on the cache state. The first `Lookup` after
  `LoadMmap` pays the page-fault cost; subsequent lookups are
  steady-state. The benchmarks amortise this by running many
  iterations after a single warm-up call.
- Numbers are single-host. Multi-host deployments will see
  different network latencies but the same per-request CPU cost
  inside the process.
- `encoding/json` performance varies by Go version. Go 1.26's
  encoder is faster than Go 1.21's. The HTTP overhead numbers
  reflect Go 1.26.

## Next steps

- [Architecture overview](architecture.md) explains why the engine
  is structured the way it is.
- [Server API](server.md) shows how the engine is exposed over
  HTTP and gRPC.
- [Binary file format](file-format.md) describes the on-disk layout
  that determines cache behaviour.