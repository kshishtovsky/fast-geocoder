// Command geocoder is the v1.0.0 release entry point of
// the geocoder engine. It loads a pre-built .bin index via
// mmap and serves it through HTTP/JSON and gRPC interfaces
// in parallel.
//
// Usage:
//
//	geocoder --db /var/lib/geocoder/countries.bin \
//	         --http :8080 \
//	         --grpc :9090
//
// Signals:
//
//	SIGINT, SIGTERM  → graceful shutdown of both servers
//	                  and clean munmap of the index file.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	geocoderpb "github.com/kshishtovsky/fast-geocoder/api/geocoder"
	"github.com/kshishtovsky/fast-geocoder/internal/index"
	grpcserver "github.com/kshishtovsky/fast-geocoder/internal/server/grpc"
	httpserver "github.com/kshishtovsky/fast-geocoder/internal/server/http"
	"google.golang.org/grpc"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("geocoder: %v", err)
	}
}

func run() error {
	var (
		dbPath   = flag.String("db", "", "path to the .bin index file (required)")
		httpAddr = flag.String("http", ":8080", "HTTP listen address (empty string disables)")
		grpcAddr = flag.String("grpc", ":9090", "gRPC listen address (empty string disables)")
		timeout  = flag.Duration("shutdown-timeout", 10*time.Second, "max time to wait for in-flight requests on shutdown")
	)
	flag.Parse()

	if *dbPath == "" {
		return errors.New("--db is required")
	}

	// Load the mmap-backed index.
	log.Printf("loading index from %s", *dbPath)
	loadStart := time.Now()
	tree, err := index.LoadMmap(*dbPath)
	if err != nil {
		return fmt.Errorf("load: %w", err)
	}
	defer func() {
		if err := tree.Close(); err != nil {
			log.Printf("tree close: %v", err)
		}
		log.Printf("index unmapped")
	}()
	log.Printf("index loaded in %s", time.Since(loadStart))

	// Root context cancelled by SIGINT/SIGTERM.
	ctx, cancel := signal.NotifyContext(context.Background(),
		syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Start HTTP and gRPC servers in parallel.
	var wg sync.WaitGroup
	var httpSrv *http.Server
	var grpcSrv *grpc.Server

	if *httpAddr != "" {
		api := httpserver.NewServer(tree)
		httpSrv = &http.Server{
			Addr:              *httpAddr,
			Handler:           api.Routes(),
			ReadHeaderTimeout: 5 * time.Second,
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Printf("HTTP listening on %s", *httpAddr)
			if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("HTTP server: %v", err)
				cancel()
			}
		}()
	}

	if *grpcAddr != "" {
		api := grpcserver.NewServer(tree)
		grpcSrv = grpc.NewServer()
		geocoderpb.RegisterGeocoderServer(grpcSrv, api)
		ln, err := net.Listen("tcp", *grpcAddr)
		if err != nil {
			return fmt.Errorf("grpc listen: %w", err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Printf("gRPC listening on %s", *grpcAddr)
			if err := grpcSrv.Serve(ln); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
				log.Printf("gRPC server: %v", err)
				cancel()
			}
		}()
	}

	// Wait for a signal.
	<-ctx.Done()
	log.Printf("shutdown signal received; draining (timeout %s)", *timeout)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), *timeout)
	defer shutdownCancel()

	if httpSrv != nil {
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP shutdown: %v", err)
		} else {
			log.Printf("HTTP drained")
		}
	}
	if grpcSrv != nil {
		// GracefulStop blocks until in-flight RPCs complete
		// or the context expires.
		stopped := make(chan struct{})
		go func() {
			grpcSrv.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
			log.Printf("gRPC drained")
		case <-shutdownCtx.Done():
			log.Printf("gRPC shutdown timeout; forcing")
			grpcSrv.Stop()
		}
	}

	// Wait for goroutines to finish (with shutdown timeout).
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		log.Printf("all servers stopped")
	case <-shutdownCtx.Done():
		log.Printf("shutdown timeout exceeded; exiting")
	}
	return nil
}
