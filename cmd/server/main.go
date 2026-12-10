// Command server exposes the NAP index over HTTP.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"

	"github.com/KevinPerez2701/nap-locator-h3/internal/locator"
)

const maxSearchKm = 20

//go:embed static/index.html
var indexHTML []byte

func main() {
	dataPath := flag.String("data", "data/naps.json", "NAP inventory (JSON array)")
	res := flag.Int("res", 9, "H3 resolution of the index")
	flag.Parse()

	raw, err := os.ReadFile(*dataPath)
	if err != nil {
		log.Fatal(err)
	}
	var naps []locator.NAP
	if err := json.Unmarshal(raw, &naps); err != nil {
		log.Fatal(err)
	}
	ix, err := locator.New(naps, *res)
	if err != nil {
		log.Fatal(err)
	}

	port := os.Getenv("PORT") // set by Cloud Run
	if port == "" {
		port = "8080"
	}
	log.Printf("indexed %d NAPs at H3 resolution %d, listening on :%s", len(naps), *res, port)
	log.Fatal(http.ListenAndServe(":"+port, routes(ix)))
}

func routes(ix *locator.Index) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /nearest", func(w http.ResponseWriter, r *http.Request) {
		lat, errLat := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
		lng, errLng := strconv.ParseFloat(r.URL.Query().Get("lng"), 64)
		if errLat != nil || errLng != nil || lat < -90 || lat > 90 || lng < -180 || lng > 180 {
			writeError(w, http.StatusBadRequest, "lat and lng are required decimal degrees")
			return
		}
		maxKm := 2.0
		if s := r.URL.Query().Get("max_km"); s != "" {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v <= 0 || v > maxSearchKm {
				writeError(w, http.StatusBadRequest, "max_km must be between 0 and 20")
				return
			}
			maxKm = v
		}
		if r.URL.Query().Get("debug") == "1" {
			nap, km, ok, tr := ix.NearestTrace(lat, lng, maxKm)
			body := map[string]any{"search": traceJSON(tr)}
			if ok {
				body["nap"], body["distance_km"] = nap, km
			}
			writeJSON(w, http.StatusOK, body)
			return
		}
		nap, km, ok := ix.Nearest(lat, lng, maxKm)
		if !ok {
			writeError(w, http.StatusNotFound, "no NAP with a free port within max_km")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"nap": nap, "distance_km": km})
	})
	mux.HandleFunc("GET /naps", func(w http.ResponseWriter, _ *http.Request) {
		naps := ix.All()
		sort.Slice(naps, func(i, j int) bool { return naps[i].ID < naps[j].ID })
		writeJSON(w, http.StatusOK, naps)
	})
	mux.HandleFunc("PUT /naps/{id}/ports", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			PortsFree *int `json:"ports_free"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.PortsFree == nil {
			writeError(w, http.StatusBadRequest, `body must be {"ports_free": <int>}`)
			return
		}
		nap, err := ix.SetFreePorts(r.PathValue("id"), *body.PortsFree)
		switch {
		case errors.Is(err, locator.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeJSON(w, http.StatusOK, nap)
		}
	})
	mux.HandleFunc("GET /coverage", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, coverageGeoJSON(ix.Coverage()))
	})
	return mux
}

// coverageGeoJSON turns per-cell capacity into hexagon polygons any map can draw.
func coverageGeoJSON(stats []locator.CellStat) map[string]any {
	features := make([]map[string]any, 0, len(stats))
	for _, s := range stats {
		boundary, err := s.Cell.Boundary()
		if err != nil {
			continue
		}
		ring := make([][2]float64, 0, len(boundary)+1)
		for _, v := range boundary {
			ring = append(ring, [2]float64{v.Lng, v.Lat}) // GeoJSON is lng, lat
		}
		ring = append(ring, ring[0])
		features = append(features, map[string]any{
			"type":       "Feature",
			"geometry":   map[string]any{"type": "Polygon", "coordinates": [][][2]float64{ring}},
			"properties": map[string]any{"cell": s.Cell.String(), "naps": s.NAPs, "free_ports": s.FreePorts},
		})
	}
	return map[string]any{"type": "FeatureCollection", "features": features}
}

// traceJSON describes a search for the map: each ring's hexagons as
// [lat, lng] outlines (Leaflet's order), its bound and whether it was searched.
func traceJSON(t locator.Trace) map[string]any {
	rings := make([]map[string]any, 0, len(t.Rings))
	for _, r := range t.Rings {
		cells := make([][][2]float64, 0, len(r.Cells))
		for _, c := range r.Cells {
			b, err := c.Boundary()
			if err != nil {
				continue
			}
			outline := make([][2]float64, 0, len(b))
			for _, v := range b {
				outline = append(outline, [2]float64{v.Lat, v.Lng})
			}
			cells = append(cells, outline)
		}
		rings = append(rings, map[string]any{
			"k": r.K, "bound_km": r.BoundKm, "scanned": r.Scanned, "naps_checked": r.NAPsChecked, "cells": cells,
		})
	}
	return map[string]any{"origin_cell": t.Origin.String(), "naps_checked": t.NAPsChecked, "stop": t.Stop, "rings": rings}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
