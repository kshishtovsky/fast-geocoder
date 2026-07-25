// Package httpserver exposes the geocoder engine as a
// plain HTTP/JSON endpoint:
//
//	GET /lookup?lat=55.7558&lon=37.6173
//	-> 200 OK
//	   {"found":true,"polygon_id":643,"latency_ns":9170}
//
//	GET /lookup?lat=0&lon=0
//	-> 200 OK
//	   {"found":false}
//
// The handler is safe for concurrent use; the engine itself
// is read-only after Build/LoadMmap and shares no locks.
package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kshishtovsky/fast-geocoder/internal/index"
)

// response is the JSON shape returned by /lookup. It is
// pooled to keep GC pressure off the hot path.
type response struct {
	Found     bool   `json:"found"`
	PolygonID uint32 `json:"polygon_id,omitempty"`
	LatencyNS int64  `json:"latency_ns,omitempty"`
}

// responsePool reuses the struct (not the bytes — the
// bytes still need to be re-encoded). The benefit of
// pooling the struct is that we avoid the allocation
// cost on every request; the JSON encoder still has
// to allocate the byte buffer for the wire format.
var responsePool = sync.Pool{
	New: func() any { return &response{} },
}

// Server is a stateless HTTP wrapper around an *index.Tree.
// It is safe to register the same *Server with multiple
// http.ServeMux paths.
type Server struct {
	tree    *index.Tree
	started time.Time
	// requestCount is a monotonic counter for ops/sec
	// introspection (could be exposed via /stats later).
	requestCount atomic.Uint64
}

// NewServer wraps an already-loaded Tree. The tree must
// stay alive as long as the server is in use; the server
// does NOT take ownership (the caller closes it).
func NewServer(tree *index.Tree) *Server {
	return &Server{
		tree:    tree,
		started: time.Now(),
	}
}

// Routes returns an http.Handler with all endpoints
// registered. Mount at "/" on a fresh mux for a stand-alone
// server, or under a prefix on a shared mux.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/lookup", s.handleLookup)
	mux.HandleFunc("/healthz", s.handleHealth)
	return mux
}

// handleLookup serves GET /lookup?lat=...&lon=...
func (s *Server) handleLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.requestCount.Add(1)

	q := r.URL.Query()
	latStr := q.Get("lat")
	lonStr := q.Get("lon")
	if latStr == "" || lonStr == "" {
		http.Error(w, `missing required "lat" or "lon" query parameter`, http.StatusBadRequest)
		return
	}
	lat, err := strconv.ParseFloat(latStr, 64)
	if err != nil {
		http.Error(w, fmt.Sprintf("invalid lat: %v", err), http.StatusBadRequest)
		return
	}
	lon, err := strconv.ParseFloat(lonStr, 64)
	if err != nil {
		http.Error(w, fmt.Sprintf("invalid lon: %v", err), http.StatusBadRequest)
		return
	}

	start := time.Now()
	id, ok := s.tree.Lookup(lat, lon)
	latency := time.Since(start).Nanoseconds()

	resp := responsePool.Get().(*response)
	resp.Found = ok
	resp.PolygonID = id
	resp.LatencyNS = latency

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	// Reset before putting back so we don't leak the
	// previous call's data into the next user.
	defer func() {
		resp.Found = false
		resp.PolygonID = 0
		resp.LatencyNS = 0
		responsePool.Put(resp)
	}()
	_ = json.NewEncoder(w).Encode(resp)
}

// handleHealth returns 200 OK with "ok" body. Useful for
// load-balancer probes.
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

// RequestCount returns the cumulative number of lookup
// requests served since the server was created.
func (s *Server) RequestCount() uint64 {
	return s.requestCount.Load()
}

// Uptime returns how long the server has been running.
func (s *Server) Uptime() time.Duration {
	return time.Since(s.started)
}
