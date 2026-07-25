# In-Memory Reverse Geocoding Engine

Ultra-low-latency reverse geocoding engine: coordinates → administrative region.

## Status
- [x] Bootstrap project, geometry primitives (zero-allocation)
- [ ] Spatial index (Hilbert curve / R-tree)
- [ ] Binary format loader (mmap)
- [ ] HTTP server
- [ ] Observability (Prometheus, OTel)

## Conventions
- Go `1.26+`, no CGO.
- Hot path: zero allocations, value-type geometry.
- Linter: `golangci-lint` (strict).
- Tests: `go test -race -benchmem`.
