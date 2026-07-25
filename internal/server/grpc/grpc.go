// Package grpcserver exposes the geocoder engine as a
// gRPC service defined in api/geocoder/geocoder.proto.
//
// The implementation defers the heavy lifting to the
// underlying *index.Tree, which is read-only and safe
// for concurrent calls. The handler itself does no
// per-request allocation beyond the gRPC frame and
// the auto-generated proto types.
package grpcserver

import (
	"context"

	geocoderpb "github.com/kshishtovsky/fast-geocoder/api/geocoder"
	"github.com/kshishtovsky/fast-geocoder/internal/index"
)

// Server is the gRPC-side wrapper around an *index.Tree.
// It implements geocoderpb.GeocoderServer.
type Server struct {
	geocoderpb.UnimplementedGeocoderServer
	tree *index.Tree
}

// NewServer returns a Server that delegates Lookup to the
// given tree. The tree must remain valid for the lifetime
// of the server.
func NewServer(tree *index.Tree) *Server {
	return &Server{tree: tree}
}

// Lookup implements the Geocoder.Lookup RPC. It is safe
// for concurrent use.
func (s *Server) Lookup(_ context.Context, req *geocoderpb.LookupRequest) (*geocoderpb.LookupResponse, error) {
	pt := req.GetPoint()
	id, ok := s.tree.Lookup(pt.GetLat(), pt.GetLon())

	// Reuse the response object. proto.Marshal reuse
	// patterns: the gRPC framework takes ownership of
	// the returned message and releases it via
	// runtime.SetFinalizer for the next garbage
	// collection. We can either return a fresh
	// message per call (cheap) or sync.Pool the
	// response type. For now: fresh per call, since
	// the per-call cost is dominated by the Lookup
	// itself (≈ 9 µs).
	resp := &geocoderpb.LookupResponse{
		Found:     ok,
		PolygonId: id,
	}
	return resp, nil
}
