# Server binary

`cmd/geocoder` is the long-running process that loads a pre-built
`.bin` file via `mmap` and answers point-in-region queries over
HTTP/JSON and gRPC.

This document covers the command-line flags, the two wire
protocols, and the shutdown semantics.

## Synopsis

```text
geocoder --db <file.bin> [--http <addr>] [--grpc <addr>]
       [--shutdown-timeout <dur>]
```

At least one of `--http` or `--grpc` must be a non-empty listen
address. Passing `--http=""` or `--grpc=""` disables that server.

## Flags

| Flag                 | Type            | Default | Description                                                |
| -------------------- | --------------- | ------- | ---------------------------------------------------------- |
| `--db`               | string          | (empty) | Path to the `.bin` index file. Required.                   |
| `--http`             | string          | `:8080` | HTTP listen address. Empty disables the HTTP server.      |
| `--grpc`             | string          | `:9090` | gRPC listen address. Empty disables the gRPC server.      |
| `--shutdown-timeout` | `time.Duration` | `10s`   | Max time to wait for in-flight requests on shutdown.       |

The HTTP and gRPC servers share the same `Tree`. They run in
separate goroutines and write to the same `log.Logger` (the
process's stderr). On startup, the binary logs the loaded file
size and the load duration.

## Startup

The binary:

1. Parses flags.
2. Calls `index.LoadMmap(dbPath)`. This `open(2)`s the file,
   `mmap`s it with `PROT_READ, MAP_SHARED`, validates the header,
   and returns a `*Tree` whose slices alias the mmap region.
3. Constructs an HTTP `*Server` (if `--http != ""`) and a gRPC
   `*grpc.Server` (if `--grpc != ""`). Both wrap the same
   `*Tree`.
4. Starts each server in its own goroutine.
5. Blocks on a `signal.NotifyContext` watching for `SIGINT` and
   `SIGTERM`.

The mmap step is on the order of tens of microseconds. The startup
log shows the load duration:

```text
loading index from data/countries.bin
index loaded in 29.263µs
HTTP listening on :8080
gRPC listening on :9090
```

## HTTP API

### `GET /lookup?lat=<float>&lon=<float>`

Returns a JSON object. The two parameters are required. Both must
parse as IEEE-754 doubles; anything else returns HTTP 400.

On a hit, the response is:

```json
{
  "found": true,
  "polygon_id": 643,
  "latency_ns": 9170
}
```

On a miss, the response is:

```json
{
  "found": false,
  "latency_ns": 8730
}
```

`polygon_id` is the user-supplied ID assigned at build time. With
Natural Earth admin-0 data this is `ISO_N3`; with custom data it
is whatever the builder extracted from the GeoJSON `properties`.

`latency_ns` is the wall-clock duration of the engine call, in
nanoseconds. It does not include HTTP overhead; see
[`performance.md`](performance.md) for the breakdown.

On invalid input (missing or non-numeric parameters), the response
is HTTP 400 with a plain-text body. On the wrong HTTP method, the
response is HTTP 405.

### `GET /healthz`

Returns `200 OK` with the body `ok`. Suitable for load-balancer
probes. No rate limiting.

## gRPC API

The service is defined in
[`api/geocoder/geocoder.proto`](../api/geocoder/geocoder.proto).
The generated Go bindings live in
[`api/geocoder/geocoder_grpc.pb.go`](../api/geocoder/geocoder_grpc.pb.go).
Wire-level clients in any language that supports gRPC over
HTTP/2 can call the service.

```protobuf
syntax = "proto3";
package geocoder.v1;

message Point         { double lat = 1; double lon = 2; }
message LookupRequest { Point point = 1; }
message LookupResponse {
  bool   found      = 1;
  uint32 polygon_id = 2;
}

service Geocoder {
  rpc Lookup(LookupRequest) returns (LookupResponse);
}
```

The contract is intentionally minimal. There is exactly one RPC,
`Lookup`, that takes a `Point` and returns a `LookupResponse`.
When `found` is `false`, `polygon_id` is zero.

The gRPC server uses the same `*Tree` as the HTTP server. Both
protocols are safe to call concurrently; `Tree.Lookup` performs no
heap allocation.

## Concurrency

`Tree.Lookup` is read-only and safe to call from multiple goroutines.
The HTTP server is the standard library `net/http`, which spawns a
goroutine per request. The gRPC server is `google.golang.org/grpc`,
which does the same. Neither path adds coordination overhead for the
engine.

## Shutdown

On `SIGINT` or `SIGTERM`, the binary:

1. Cancels the root context (the `signal.NotifyContext` from
   startup).
2. Calls `http.Server.Shutdown(ctx)` with the
   `--shutdown-timeout` budget. This stops accepting new
   connections and waits for in-flight requests to complete.
3. Calls `grpc.Server.GracefulStop()`. This stops accepting new
   RPCs and waits for in-flight RPCs to complete. If the timeout
   elapses before that happens, the binary falls back to
   `grpc.Server.Stop()` to force-close pending streams.
4. Returns from `run()`, at which point the deferred `tree.Close()`
   unmaps the file and closes the file descriptor.

The shutdown log looks like:

```text
shutdown signal received; draining (timeout 10s)
HTTP drained
gRPC drained
all servers stopped
index unmapped
```

If the timeout expires before in-flight requests complete, the log
includes `shutdown timeout exceeded; exiting`.

## Limitations

- **Plaintext only.** The binary listens in plaintext. For
  production deployments, run it behind a TLS-terminating reverse
  proxy (nginx, Envoy, Caddy) and terminate TLS there.

- **Single binary, no fleet.** There is no built-in load balancer.
  Horizontal scaling is the operator's responsibility; the binary
  is fully stateless except for the mmap'd file, which is read-only
  and can be shared.

- **No metrics endpoint.** The server prints access info to stderr
  via the standard library's `http.Server` logger and the gRPC
  framework's log. Prometheus `/metrics` is not currently exposed.

## Worked example

```bash
# Start the server.
go run ./cmd/geocoder \
  --db   data/countries.bin \
  --http :8080 \
  --grpc :9090

# Query via HTTP.
curl -s 'http://localhost:8080/lookup?lat=55.7558&lon=37.6173'
# {"found":true,"polygon_id":643,"latency_ns":9170}

# Query via gRPC (using grpcurl if available).
grpcurl -plaintext \
  -d '{"point":{"lat":55.7558,"lon":37.6173}}' \
  :9090 geocoder.v1.Geocoder/Lookup
# {"found":true,"polygonId":"643"}

# Send SIGTERM for graceful shutdown.
kill -TERM <pid>
# shutdown signal received; draining (timeout 10s)
# HTTP drained
# gRPC drained
# all servers stopped
# index unmapped
```

## Next steps

- [Architecture overview](architecture.md) explains how the HTTP
  and gRPC servers share the engine.
- [Performance notes](performance.md) shows the per-protocol
  breakdown of latency and the HTTP overhead.
- [Binary file format](file-format.md) describes what the server
  loads into memory at startup.