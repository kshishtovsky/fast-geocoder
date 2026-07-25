// Command builder converts a GeoJSON FeatureCollection into
// the geocoder's binary `.bin` index format. It is the
// offline phase of the pipeline: read source polygons,
// simplify them, build the packed R-Tree, write the file.
//
// Usage:
//
//	builder --input countries.geojson --output tree.bin --tolerance 0.001
//
// The tolerance is the Douglas-Peucker epsilon in degrees.
// A good starting point is 0.001 (= ~111 m on the equator).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/kshishtovsky/fast-geocoder/internal/geojson"
	"github.com/kshishtovsky/fast-geocoder/internal/index"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("builder: %v", err)
	}
}

func run() error {
	var (
		inputPath  string
		outputPath string
		tolerance  float64
		verbose    bool
	)
	flag.StringVar(&inputPath, "input", "", "path to input GeoJSON (FeatureCollection)")
	flag.StringVar(&outputPath, "output", "", "path to output binary index (.bin)")
	flag.Float64Var(&tolerance, "tolerance", 0.001, "Douglas-Peucker epsilon in degrees (e.g. 0.001 = ~111 m)")
	flag.BoolVar(&verbose, "verbose", false, "print per-polygon diagnostics")
	flag.Parse()

	if inputPath == "" {
		return fmt.Errorf("--input is required")
	}
	if outputPath == "" {
		return fmt.Errorf("--output is required")
	}
	if tolerance < 0 {
		return fmt.Errorf("--tolerance must be non-negative, got %v", tolerance)
	}

	totalStart := time.Now()

	// 1) Read GeoJSON.
	readStart := time.Now()
	polys, err := geojson.Read(inputPath)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	readDur := time.Since(readStart)

	// Assign sequential IDs to polygons that have no usable
	// ID in their properties. We start at 1 so a zero ID can
	// be used as "unset" later if needed.
	autoID := uint32(1)
	for i := range polys {
		if polys[i].ID == 0 {
			polys[i].ID = autoID
			autoID++
		}
	}

	// 2) Simplify.
	simpStart := time.Now()
	origTotal, simpTotal := geojson.SimplifyPolygons(polys, tolerance)
	simpDur := time.Since(simpStart)

	// 3) Build the tree.
	buildStart := time.Now()
	indexPolys := make([]index.Polygon, len(polys))
	for i, p := range polys {
		lons := make([]float64, len(p.Vertices))
		lats := make([]float64, len(p.Vertices))
		for j, v := range p.Vertices {
			lons[j] = v.Lon
			lats[j] = v.Lat
		}
		indexPolys[i] = index.Polygon{
			ID:  p.ID,
			Lon: lons,
			Lat: lats,
		}
	}
	tree := index.Build(indexPolys)
	buildDur := time.Since(buildStart)

	// 4) Save.
	saveStart := time.Now()
	if err := tree.Save(outputPath); err != nil {
		return fmt.Errorf("save: %w", err)
	}
	saveDur := time.Since(saveStart)
	totalDur := time.Since(totalStart)

	// Reduction stats.
	var reduction float64
	if origTotal > 0 {
		reduction = 1.0 - float64(simpTotal)/float64(origTotal)
	}

	// Report.
	fmt.Println("=== geocoder builder ===")
	fmt.Printf("input:           %s\n", inputPath)
	fmt.Printf("output:          %s\n", outputPath)
	fmt.Printf("tolerance:       %.6f degrees\n", tolerance)
	fmt.Println()
	fmt.Println("statistics:")
	fmt.Printf("  polygons:      %d\n", len(polys))
	fmt.Printf("  vertices orig: %d\n", origTotal)
	fmt.Printf("  vertices simp: %d\n", simpTotal)
	fmt.Printf("  reduction:     %.2f%%\n", reduction*100)
	fmt.Println()
	fmt.Println("timing:")
	fmt.Printf("  read:          %s\n", readDur.Round(time.Microsecond))
	fmt.Printf("  simplify:      %s\n", simpDur.Round(time.Microsecond))
	fmt.Printf("  build:         %s\n", buildDur.Round(time.Microsecond))
	fmt.Printf("  save:          %s\n", saveDur.Round(time.Microsecond))
	fmt.Printf("  total:         %s\n", totalDur.Round(time.Microsecond))
	fmt.Println()
	if verbose {
		fmt.Println("per-polygon (first 10):")
		for i := 0; i < len(polys) && i < 10; i++ {
			fmt.Printf("  id=%-6d  verts=%d\n",
				polys[i].ID, len(polys[i].Vertices))
		}
	}
	fmt.Println("done.")

	_ = os.Stdout.Sync()
	return nil
}
