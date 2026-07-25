package index

import (
	"math/rand"
	"path/filepath"
	"testing"
)

// benchRng returns a deterministic PRNG. Avoids the test-package
// `rand.New` collision with the global state.
func benchRng() *rand.Rand {
	return rand.New(rand.NewSource(42))
}

func BenchmarkSave(b *testing.B) {
	rng := benchRng()
	polys := make([]Polygon, 10_000)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.001 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	tr := Build(polys)
	path := filepath.Join(b.TempDir(), "save.gcdr")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := tr.Save(path); err != nil {
			b.Fatalf("Save: %v", err)
		}
	}
}

func BenchmarkLoadMmap(b *testing.B) {
	// Build the fixture once. The build/save cost is
	// excluded from the timed section.
	dir := b.TempDir()
	rng := benchRng()
	polys := make([]Polygon, 10_000)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.001 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	tr := Build(polys)
	path := filepath.Join(dir, "load.gcdr")
	if err := tr.Save(path); err != nil {
		b.Fatalf("setup Save: %v", err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		loaded, err := LoadMmap(path)
		if err != nil {
			b.Fatalf("LoadMmap: %v", err)
		}
		_ = loaded.Close()
	}
}

// BenchmarkLoadMmap_Large measures startup with a 100k-polygon
// fixture. The hot number is still the per-iteration LoadMmap
// time, but the file is ~30 MB so the kernel must fault in
// many pages on first mmap.
func BenchmarkLoadMmap_Large(b *testing.B) {
	if testing.Short() {
		b.Skip("skip in -short")
	}
	dir := b.TempDir()
	rng := benchRng()
	polys := make([]Polygon, 100_000)
	for i := range polys {
		cx := rng.Float64()*360 - 180
		cy := rng.Float64()*160 - 80
		side := 0.001 + rng.Float64()*0.5
		polys[i] = unitSquareCCW(uint32(i+1), cx, cy, side)
	}
	tr := Build(polys)
	path := filepath.Join(dir, "load-large.gcdr")
	if err := tr.Save(path); err != nil {
		b.Fatalf("setup Save: %v", err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		loaded, err := LoadMmap(path)
		if err != nil {
			b.Fatalf("LoadMmap: %v", err)
		}
		_ = loaded.Close()
	}
}
