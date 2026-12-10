// Package locator answers "which fiber access point (NAP) with a free port is
// closest to this customer?" using Uber's H3 hexagonal grid as a spatial index.
package locator

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/uber/h3-go/v4"
)

// NAP is a fiber access point: a splitter box with a fixed number of ports.
type NAP struct {
	ID         string  `json:"id"`
	Feeder     string  `json:"feeder"`
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
	PortsTotal int     `json:"ports_total"`
	PortsFree  int     `json:"ports_free"`
}

// ErrNotFound is returned when a NAP id is unknown.
var ErrNotFound = errors.New("nap not found")

// Index keeps every NAP bucketed by the H3 cell that contains it.
// Reads (Nearest, Coverage) share a read lock; port updates take the write lock.
type Index struct {
	mu     sync.RWMutex
	res    int
	byID   map[string]*NAP
	byCell map[h3.Cell][]*NAP
}

// New builds an index at the given H3 resolution (9 is about 0.1 km² per cell).
func New(naps []NAP, res int) (*Index, error) {
	ix := &Index{res: res, byID: make(map[string]*NAP, len(naps)), byCell: make(map[h3.Cell][]*NAP)}
	for i := range naps {
		n := naps[i]
		if n.PortsFree < 0 || n.PortsFree > n.PortsTotal {
			return nil, fmt.Errorf("nap %s: ports_free %d out of range 0..%d", n.ID, n.PortsFree, n.PortsTotal)
		}
		if _, dup := ix.byID[n.ID]; dup {
			return nil, fmt.Errorf("duplicate nap id %s", n.ID)
		}
		cell, err := h3.LatLngToCell(h3.NewLatLng(n.Lat, n.Lng), res)
		if err != nil {
			return nil, fmt.Errorf("nap %s: %w", n.ID, err)
		}
		ix.byID[n.ID] = &n
		ix.byCell[cell] = append(ix.byCell[cell], &n)
	}
	return ix, nil
}

// Nearest returns the closest NAP with at least one free port within maxKm of
// (lat, lng), its distance in km, and whether one was found.
//
// It searches the query's cell, then ring 1 around it, then ring 2, and so on.
// Finding a candidate is not enough to stop: a NAP just across the edge of the
// query's cell can be closer than one at the far side of it. So before each
// ring it computes how close any point of that ring (or anything beyond it)
// can possibly be, and stops only when that bound exceeds the best distance.
func (ix *Index) Nearest(lat, lng, maxKm float64) (NAP, float64, bool) {
	return ix.nearest(lat, lng, maxKm, nil)
}

// RingTrace records what the search did with one ring.
type RingTrace struct {
	K           int
	Cells       []h3.Cell
	BoundKm     float64 // closest any point of this ring (or beyond) can be
	Scanned     bool    // false for the ring the bound ruled out
	NAPsChecked int
}

// Trace explains one search, for the map's "show search" view.
type Trace struct {
	Origin      h3.Cell
	Rings       []RingTrace
	NAPsChecked int
	Stop        string
}

// NearestTrace is Nearest plus a record of every ring it looked at.
func (ix *Index) NearestTrace(lat, lng, maxKm float64) (NAP, float64, bool, Trace) {
	var t Trace
	n, km, ok := ix.nearest(lat, lng, maxKm, &t)
	return n, km, ok, t
}

func (ix *Index) nearest(lat, lng, maxKm float64, t *Trace) (NAP, float64, bool) {
	q := h3.NewLatLng(lat, lng)
	origin, err := h3.LatLngToCell(q, ix.res)
	if err != nil || !(maxKm > 0) || math.IsInf(maxKm, 1) { // an unbounded search never ends when no port is free
		return NAP{}, 0, false
	}
	if t != nil {
		t.Origin = origin
	}

	ix.mu.RLock()
	defer ix.mu.RUnlock()

	var best *NAP
	bestKm := math.Inf(1)
	for k := 0; ; k++ {
		ring, err := origin.GridRing(k)
		if err != nil {
			return NAP{}, 0, false
		}
		// Every point outside the disk of radius k-1 lies in ring k or must
		// cross it, so this bounds the rest of the search.
		bound := ringLowerBoundKm(q, ring)
		if bound > maxKm || bound >= bestKm {
			if t != nil {
				t.Rings = append(t.Rings, RingTrace{K: k, Cells: ring, BoundKm: bound})
				t.Stop = "bound above max_km"
				if bound >= bestKm {
					t.Stop = "bound above best distance"
				}
			}
			break
		}
		checked := 0
		for _, cell := range ring {
			for _, n := range ix.byCell[cell] {
				checked++
				if n.PortsFree == 0 {
					continue
				}
				if d := h3.GreatCircleDistanceKm(q, h3.NewLatLng(n.Lat, n.Lng)); d < bestKm {
					best, bestKm = n, d
				}
			}
		}
		if t != nil {
			t.Rings = append(t.Rings, RingTrace{K: k, Cells: ring, BoundKm: bound, Scanned: true, NAPsChecked: checked})
			t.NAPsChecked += checked
		}
	}
	if best == nil || bestKm > maxKm {
		return NAP{}, 0, false
	}
	return *best, bestKm, true
}

// All returns a copy of every NAP, for drawing them on a map.
func (ix *Index) All() []NAP {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]NAP, 0, len(ix.byID))
	for _, n := range ix.byID {
		out = append(out, *n)
	}
	return out
}

// ringLowerBoundKm is the smallest possible distance from q to any point of the
// given cells: distance to each cell's centre minus that cell's radius.
func ringLowerBoundKm(q h3.LatLng, ring []h3.Cell) float64 {
	bound := math.Inf(1)
	for _, c := range ring {
		center, err := c.LatLng()
		if err != nil {
			return 0 // cannot bound: keep searching
		}
		if d := h3.GreatCircleDistanceKm(q, center) - cellRadiusKm(c, center); d < bound {
			bound = d
		}
	}
	return math.Max(bound, 0)
}

// cellRadiusKm is the distance from the centre to the farthest vertex, padded
// by 1% because cell edges are not perfectly straight on the sphere.
func cellRadiusKm(c h3.Cell, center h3.LatLng) float64 {
	boundary, err := c.Boundary()
	if err != nil {
		return math.Inf(1)
	}
	r := 0.0
	for _, v := range boundary {
		r = math.Max(r, h3.GreatCircleDistanceKm(center, v))
	}
	return r * 1.01
}

// SetFreePorts records how many ports a NAP has free after an install or a
// disconnection.
func (ix *Index) SetFreePorts(id string, free int) (NAP, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	n, ok := ix.byID[id]
	if !ok {
		return NAP{}, ErrNotFound
	}
	if free < 0 || free > n.PortsTotal {
		return NAP{}, fmt.Errorf("ports_free %d out of range 0..%d", free, n.PortsTotal)
	}
	n.PortsFree = free
	return *n, nil
}

// CellStat is the free capacity of one hexagon.
type CellStat struct {
	Cell      h3.Cell
	NAPs      int
	FreePorts int
}

// Coverage sums NAPs and free ports per cell, for a capacity heat map.
func (ix *Index) Coverage() []CellStat {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]CellStat, 0, len(ix.byCell))
	for cell, naps := range ix.byCell {
		s := CellStat{Cell: cell, NAPs: len(naps)}
		for _, n := range naps {
			s.FreePorts += n.PortsFree
		}
		out = append(out, s)
	}
	return out
}
