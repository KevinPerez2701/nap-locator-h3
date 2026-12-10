package locator

import (
	"fmt"
	"math"
	"math/rand"
	"sync"
	"testing"

	"github.com/uber/h3-go/v4"
)

const res = 9

// Barquisimeto, the same area the synthetic data covers.
const baseLat, baseLng = 10.0678, -69.3474

func mustIndex(t testing.TB, naps []NAP) *Index {
	t.Helper()
	ix, err := New(naps, res)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// bruteNearest checks every NAP. It is the reference the index must match.
func bruteNearest(naps []NAP, lat, lng, maxKm float64) (NAP, float64, bool) {
	q := h3.NewLatLng(lat, lng)
	var best NAP
	bestKm := math.Inf(1)
	for _, n := range naps {
		if n.PortsFree == 0 {
			continue
		}
		if d := h3.GreatCircleDistanceKm(q, h3.NewLatLng(n.Lat, n.Lng)); d < bestKm {
			best, bestKm = n, d
		}
	}
	return best, bestKm, bestKm <= maxKm
}

func randomNAPs(rng *rand.Rand, count int, spreadKm float64) []NAP {
	naps := make([]NAP, count)
	for i := range naps {
		free := rng.Intn(17)
		if rng.Float64() < 0.2 {
			free = 0
		}
		naps[i] = NAP{
			ID:         fmt.Sprintf("N%06d", i),
			Lat:        baseLat + (rng.Float64()-0.5)*spreadKm/111.32,
			Lng:        baseLng + (rng.Float64()-0.5)*spreadKm/111.32,
			PortsTotal: 16,
			PortsFree:  free,
		}
	}
	return naps
}

func TestNearest(t *testing.T) {
	naps := []NAP{
		{ID: "close-full", Lat: baseLat + 0.0005, Lng: baseLng, PortsTotal: 16, PortsFree: 0},
		{ID: "mid", Lat: baseLat + 0.002, Lng: baseLng, PortsTotal: 16, PortsFree: 3},
		{ID: "far", Lat: baseLat + 0.02, Lng: baseLng, PortsTotal: 16, PortsFree: 16},
	}
	ix := mustIndex(t, naps)

	tests := []struct {
		name    string
		lat     float64
		maxKm   float64
		wantID  string
		wantHit bool
	}{
		{"skips the closer NAP that is full", baseLat, 5, "mid", true},
		{"query next to the far NAP", baseLat + 0.0199, 5, "far", true},
		{"nothing within the limit", baseLat - 0.05, 1, "", false},
		{"zero limit finds nothing", baseLat, 0, "", false},
		{"infinite limit is rejected", baseLat, math.Inf(1), "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _, ok := ix.Nearest(tc.lat, baseLng, tc.maxKm)
			if ok != tc.wantHit || got.ID != tc.wantID {
				t.Fatalf("got (%q, %v), want (%q, %v)", got.ID, ok, tc.wantID, tc.wantHit)
			}
		})
	}
}

// A NAP just across the edge of the query's cell is closer than one at the
// far side of the same cell. Stopping at the first cell with a hit gets it wrong.
func TestNearestAcrossCellEdge(t *testing.T) {
	cell, _ := h3.LatLngToCell(h3.NewLatLng(baseLat, baseLng), res)
	c, _ := cell.LatLng()
	b, _ := cell.Boundary()
	mid := h3.NewLatLng((b[0].Lat+b[1].Lat)/2, (b[0].Lng+b[1].Lng)/2) // middle of one edge
	at := func(f float64) h3.LatLng {                                 // point on the line centre -> edge midpoint
		return h3.NewLatLng(c.Lat+f*(mid.Lat-c.Lat), c.Lng+f*(mid.Lng-c.Lng))
	}
	q, inside, across := at(0.9), at(-0.5), at(1.1)

	cellOf := func(p h3.LatLng) h3.Cell { x, _ := h3.LatLngToCell(p, res); return x }
	if cellOf(q) != cell || cellOf(inside) != cell || cellOf(across) == cell {
		t.Fatal("test geometry is wrong: points are not where the test expects")
	}

	ix := mustIndex(t, []NAP{
		{ID: "same-cell", Lat: inside.Lat, Lng: inside.Lng, PortsTotal: 16, PortsFree: 1},
		{ID: "next-cell", Lat: across.Lat, Lng: across.Lng, PortsTotal: 16, PortsFree: 1},
	})
	if got, _, _ := ix.Nearest(q.Lat, q.Lng, 5); got.ID != "next-cell" {
		t.Fatalf("got %q, want next-cell", got.ID)
	}
}

// Property test: on random data, the index and the brute-force scan agree.
func TestNearestMatchesBruteForce(t *testing.T) {
	rng := rand.New(rand.NewSource(27))
	for _, spread := range []float64{0.5, 3, 15} { // dense to sparse
		naps := randomNAPs(rng, 2000, spread)
		ix := mustIndex(t, naps)
		for i := 0; i < 500; i++ {
			lat := baseLat + (rng.Float64()-0.5)*1.5*spread/111.32
			lng := baseLng + (rng.Float64()-0.5)*1.5*spread/111.32
			maxKm := rng.Float64() * spread
			_, wantKm, wantOK := bruteNearest(naps, lat, lng, maxKm)
			_, gotKm, gotOK := ix.Nearest(lat, lng, maxKm)
			if gotOK != wantOK || (wantOK && math.Abs(gotKm-wantKm) > 1e-9) {
				t.Fatalf("spread %.1f km, query (%f, %f), max %.2f km: got (%.6f, %v), want (%.6f, %v)",
					spread, lat, lng, maxKm, gotKm, gotOK, wantKm, wantOK)
			}
		}
	}
}

func TestSetFreePorts(t *testing.T) {
	ix := mustIndex(t, []NAP{{ID: "a", Lat: baseLat, Lng: baseLng, PortsTotal: 16, PortsFree: 1}})

	if _, err := ix.SetFreePorts("a", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := ix.Nearest(baseLat, baseLng, 1); ok {
		t.Fatal("a full NAP must not be returned")
	}
	if _, err := ix.SetFreePorts("a", 17); err == nil {
		t.Fatal("more free ports than total must fail")
	}
	if _, err := ix.SetFreePorts("missing", 1); err != ErrNotFound {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestNewRejectsBadData(t *testing.T) {
	if _, err := New([]NAP{{ID: "a", PortsTotal: 16, PortsFree: 20}}, res); err == nil {
		t.Fatal("ports_free above total must fail")
	}
	if _, err := New([]NAP{{ID: "a", PortsTotal: 16}, {ID: "a", PortsTotal: 16}}, res); err == nil {
		t.Fatal("duplicate id must fail")
	}
}

func TestCoverage(t *testing.T) {
	ix := mustIndex(t, []NAP{
		{ID: "a", Lat: baseLat, Lng: baseLng, PortsTotal: 16, PortsFree: 3},
		{ID: "b", Lat: baseLat, Lng: baseLng, PortsTotal: 16, PortsFree: 4},
		{ID: "c", Lat: baseLat + 0.05, Lng: baseLng, PortsTotal: 16, PortsFree: 1},
	})
	cov := ix.Coverage()
	total := 0
	for _, s := range cov {
		total += s.FreePorts
	}
	if len(cov) != 2 || total != 8 {
		t.Fatalf("got %d cells and %d free ports, want 2 and 8", len(cov), total)
	}
}

// Run with -race: installs and lookups at the same time must not race.
func TestConcurrentUpdatesAndQueries(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	naps := randomNAPs(rng, 1000, 3)
	ix := mustIndex(t, naps)

	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if w%2 == 0 {
					_, _ = ix.SetFreePorts(naps[(w*200+i)%len(naps)].ID, i%17)
				} else {
					ix.Nearest(baseLat, baseLng, 3)
					ix.Coverage()
				}
			}
		}(w)
	}
	wg.Wait()
}

func benchmarkData(b *testing.B) ([]NAP, *Index, [][2]float64) {
	rng := rand.New(rand.NewSource(27))
	naps := randomNAPs(rng, 100_000, 30) // a metro area, 30 km across
	ix := mustIndex(b, naps)
	queries := make([][2]float64, 1024)
	for i := range queries {
		queries[i] = [2]float64{baseLat + (rng.Float64()-0.5)*30/111.32, baseLng + (rng.Float64()-0.5)*30/111.32}
	}
	return naps, ix, queries
}

func BenchmarkNearestH3(b *testing.B) {
	_, ix, queries := benchmarkData(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q := queries[i%len(queries)]
		ix.Nearest(q[0], q[1], 5)
	}
}

func BenchmarkNearestBruteForce(b *testing.B) {
	naps, _, queries := benchmarkData(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q := queries[i%len(queries)]
		bruteNearest(naps, q[0], q[1], 5)
	}
}

// The trace of the cell-edge case: ring 0 and ring 1 are searched, ring 2 is
// ruled out by the bound, and the answer matches the untraced search.
func TestNearestTrace(t *testing.T) {
	cell, _ := h3.LatLngToCell(h3.NewLatLng(baseLat, baseLng), res)
	c, _ := cell.LatLng()
	b, _ := cell.Boundary()
	mid := h3.NewLatLng((b[0].Lat+b[1].Lat)/2, (b[0].Lng+b[1].Lng)/2)
	at := func(f float64) h3.LatLng {
		return h3.NewLatLng(c.Lat+f*(mid.Lat-c.Lat), c.Lng+f*(mid.Lng-c.Lng))
	}
	q, inside, across := at(0.9), at(-0.5), at(1.1)
	ix := mustIndex(t, []NAP{
		{ID: "same-cell", Lat: inside.Lat, Lng: inside.Lng, PortsTotal: 16, PortsFree: 1},
		{ID: "next-cell", Lat: across.Lat, Lng: across.Lng, PortsTotal: 16, PortsFree: 1},
	})

	got, km, ok, tr := ix.NearestTrace(q.Lat, q.Lng, 5)
	want, wantKm, _ := ix.Nearest(q.Lat, q.Lng, 5)
	if !ok || got.ID != want.ID || km != wantKm {
		t.Fatalf("trace answer %q %.4f differs from Nearest %q %.4f", got.ID, km, want.ID, wantKm)
	}
	if tr.Origin != cell || len(tr.Rings) != 3 {
		t.Fatalf("want origin %v and 3 rings, got %v and %d", cell, tr.Origin, len(tr.Rings))
	}
	if !tr.Rings[0].Scanned || !tr.Rings[1].Scanned || tr.Rings[2].Scanned {
		t.Fatalf("want rings 0 and 1 scanned, ring 2 ruled out: %+v", tr.Rings)
	}
	if len(tr.Rings[1].Cells) != 6 || tr.NAPsChecked != 2 || tr.Stop != "bound above best distance" {
		t.Fatalf("got %d cells in ring 1, %d NAPs checked, stop %q", len(tr.Rings[1].Cells), tr.NAPsChecked, tr.Stop)
	}
	if tr.Rings[2].BoundKm < km {
		t.Fatalf("ring 2 bound %.4f must be at least the best distance %.4f", tr.Rings[2].BoundKm, km)
	}
}
