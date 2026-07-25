# Builder CLI

`cmd/builder` is the offline tool that converts a GeoJSON
`FeatureCollection` into the engine's binary `.bin` format. It runs
the read, simplify, project, and pack stages in one process and
writes the result to disk.

This document covers the command-line flags, the input formats the
tool accepts, the simplifications it performs, and the output it
prints.

## Synopsis

```text
builder --input <file.geojson> --output <file.bin> [flags]
```

## Flags

| Flag          | Type     | Default     | Required | Description                                                  |
| ------------- | -------- | ----------- | -------- | ------------------------------------------------------------ |
| `--input`     | string   | (empty)     | Yes      | Path to a GeoJSON `FeatureCollection`.                       |
| `--output`    | string   | (empty)     | Yes      | Path to the output `.bin` file. Overwrites if it exists.    |
| `--tolerance` | `float64`| `0.001`     | No       | Douglas-Peucker epsilon in degrees.                          |
| `--verbose`   | bool     | `false`     | No       | Print per-polygon diagnostics in addition to the summary.   |

The tool returns a non-zero exit code if either `--input` or `--output`
is missing, if the input file cannot be read, or if the output file
cannot be written. Parsing errors in the GeoJSON file are reported
with the byte offset of the failure.

## Input format

The tool accepts GeoJSON in the [RFC 7946] format. Only the top-level
`FeatureCollection` shape is supported; passing a different geometry
type produces a clear error.

[RFC 7946]: https://datatracker.ietf.org/doc/html/rfc7946

Each `Feature` is read independently. The geometry must be a
`Polygon` or `MultiPolygon`. Other geometry types
(`Point`, `LineString`, `GeometryCollection`) are silently skipped.
Polygon IDs are taken from the first matching key in the
`properties` bag:

1. `ISO_N3` (numeric), used by Natural Earth admin-0.
2. `id` (string or numeric).
3. `iso_a3` or `ISO_A3` (string or numeric).
4. If the string fails to parse as a base-10 integer, it is hashed
   with FNV-1a and stored as a `uint32`. Two distinct features with
   the same name will collide and overwrite each other.
5. If no usable property exists, the builder assigns a sequential
   ID starting at 1.

For `MultiPolygon` features, every constituent polygon (outer ring
and inner rings) is extracted as a stand-alone polygon, all sharing
the feature's ID. The inner rings are treated as independent
polygons; the engine does not currently encode the parent-child
relationship. If you need to model holes, post-process the
FeatureCollection before passing it to the builder.

The coordinate order in GeoJSON is `[longitude, latitude]`. The
builder does not interpret `Z` or `M` coordinates; vertices with
extra dimensions are read but only the first two are used.

## Tolerance

The `--tolerance` flag is the epsilon of Douglas-Peucker
simplification, expressed in degrees of latitude or longitude. The
algorithm is applied per ring, before the projection step.

| Tolerance (degrees) | Approximate ground distance        |
| -------------------- | ---------------------------------- |
| `0.001`              | 111 m on the meridian              |
| `0.005`              | 555 m                              |
| `0.01`               | 1.1 km                             |
| `0.1`                | 11 km                              |

The unit is degrees, not metres, because the simplification runs in
the WGS-84 input space, before the Web Mercator projection. Picking
a tolerance in degrees keeps the choice geographically uniform: at
the equator and at high latitudes, the same epsilon corresponds to
roughly the same ground distance along the meridian. (Distances
along parallels shrink with `cos(latitude)`, which is the standard
Web Mercator distortion and not something the builder tries to
correct.)

<!-- prettier-ignore -->
> [!TIP]
> If you are not sure where to start, `0.001` is a sensible default
> for game-scale reverse geocoding. For finer-grained use cases
> (point-in-region at city-block resolution) use `0.0005` or
> smaller; for very coarse uses (continent-level) use `0.05` or
> larger.

## What the tool prints

By default, the tool prints a summary to stdout:

```text
=== geocoder builder ===
input:           countries.geojson
output:          countries.bin
tolerance:       0.005000 degrees

statistics:
  polygons:      4289
  vertices orig: 548380
  vertices simp: 283102
  reduction:     48.37%

timing:
  read:          466.504ms
  simplify:      84.854ms
  build:         14.385ms
  save:          38.498ms
  total:         604.259ms

done.
```

The `statistics` block reports:

- **`polygons`** is the number of polygons the builder kept (after
  dropping degenerate rings with fewer than three vertices).
- **`vertices orig`** is the total vertex count across all polygons,
  before simplification.
- **`vertices simp`** is the total vertex count after
  simplification.
- **`reduction`** is `1 - simp/orig` expressed as a percentage.

The `timing` block reports wall-clock duration for each stage. Use
this to decide where to spend optimisation budget when rebuilding a
large dataset.

With `--verbose`, the tool additionally prints a `per-polygon
(first 10)` block listing the ID and vertex count of the first ten
polygons, useful for sanity-checking the ID extraction.

## Worked example

Building an index for the Natural Earth admin-0 dataset:

```bash
# Get the source GeoJSON.
curl -fsSL \
  https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_10m_admin_0_countries.geojson \
  -o data/countries.geojson

# Build with a coarser-than-default tolerance for smaller files.
go run ./cmd/builder \
  --input  data/countries.geojson \
  --output data/countries.bin \
  --tolerance 0.005

# Inspect the result.
ls -lh data/countries.bin
# -rw-r--r-- 1 ... 2.4M ... countries.bin
```

The reported `reduction: 48.37%` is typical for Natural Earth at
`0.005`. The input dataset has 13 MB of GeoJSON and the output
index is 2.4 MB, a 5.4× compression.

## End-to-end script

For repeatable benchmarking and CI, the repository ships
`scripts/e2e_benchmark.sh`. The script downloads Natural Earth, runs
the builder, and reports the file sizes and the builder's stdout
summary. Run it from the repository root:

```bash
scripts/e2e_benchmark.sh                # full run
scripts/e2e_benchmark.sh --skip-build   # reuse existing data/
```

The script caches the GeoJSON for seven days. Override the URL or
the tolerance with environment variables:

```bash
GEOJSON_URL=https://example.com/regions.geojson \
TOLERANCE=0.001 \
scripts/e2e_benchmark.sh
```

## Limits and known issues

- **Single-threaded.** The builder does not parallelise the
  simplification step. For very large inputs, the `simplify` stage
  dominates wall-clock time. Parallelising is a deliberate
  non-goal for now; the engine assumes offline indexing is a
  one-shot job.

- **No incremental updates.** The builder always rewrites the
  whole output file. Editing the source GeoJSON requires a full
  rebuild.

- **No filtering.** The builder indexes every polygon in the input
  file. If you want to exclude regions (for example, Antarctica in
  some game contexts), pre-filter the GeoJSON with `jq` or a
  similar tool before passing it to the builder.

- **GeometryCollection is skipped.** The builder does not unpack
  `GeometryCollection` features. Flatten them upstream.

## Next steps

- [Binary file format](file-format.md) explains what the builder
  writes to disk.
- [Architecture overview](architecture.md) explains the role of
  the builder in the two-phase model.