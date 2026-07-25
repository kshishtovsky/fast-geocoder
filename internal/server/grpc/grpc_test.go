package grpcserver

import (
	"context"
	"net"
	"path/filepath"
	"testing"

	geocoderpb "github.com/kshishtovsky/fast-geocoder/api/geocoder"
	"github.com/kshishtovsky/fast-geocoder/internal/index"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func makeServer(t *testing.T) (*grpc.ClientConn, func()) {
	t.Helper()
	polys := []index.Polygon{
		{ID: 1, Lon: []float64{37, 38, 38, 37}, Lat: []float64{55, 55, 56, 56}},
		{ID: 2, Lon: []float64{-0.5, 0.5, 0.5, -0.5}, Lat: []float64{51, 51, 52, 52}},
	}
	tr := index.Build(polys)
	tmp := filepath.Join(t.TempDir(), "test.bin")
	if err := tr.Save(tmp); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := index.LoadMmap(tmp)
	if err != nil {
		t.Fatalf("LoadMmap: %v", err)
	}
	t.Cleanup(func() { _ = loaded.Close() })

	api := NewServer(loaded)
	srv := grpc.NewServer()
	geocoderpb.RegisterGeocoderServer(srv, api)

	lis := bufconn.Listen(1024 * 1024)
	go func() { _ = srv.Serve(lis) }()

	dialer := func(_ context.Context, _ string) (net.Conn, error) {
		return lis.Dial()
	}
	conn, err := grpc.NewClient("passthrough://bufnet",
		grpc.WithContextDialer(dialer),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	cleanup := func() {
		_ = conn.Close()
		srv.GracefulStop()
	}
	return conn, cleanup
}

func TestServer_LookupHit(t *testing.T) {
	t.Parallel()
	conn, cleanup := makeServer(t)
	defer cleanup()

	client := geocoderpb.NewGeocoderClient(conn)
	resp, err := client.Lookup(context.Background(), &geocoderpb.LookupRequest{
		Point: &geocoderpb.Point{Lat: 55.5, Lon: 37.5},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !resp.GetFound() {
		t.Errorf("Found: got false, want true")
	}
	if resp.GetPolygonId() != 1 {
		t.Errorf("PolygonId: got %d, want 1", resp.GetPolygonId())
	}
}

func TestServer_LookupMiss(t *testing.T) {
	t.Parallel()
	conn, cleanup := makeServer(t)
	defer cleanup()

	client := geocoderpb.NewGeocoderClient(conn)
	resp, err := client.Lookup(context.Background(), &geocoderpb.LookupRequest{
		Point: &geocoderpb.Point{Lat: 0, Lon: 0},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if resp.GetFound() {
		t.Errorf("Found: got true, want false")
	}
	if resp.GetPolygonId() != 0 {
		t.Errorf("PolygonId: got %d, want 0", resp.GetPolygonId())
	}
}
