package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KevinPerez2701/nap-locator-h3/internal/locator"
)

func TestRoutes(t *testing.T) {
	ix, err := locator.New([]locator.NAP{
		{ID: "F01-N001", Feeder: "F01", Lat: 10.0678, Lng: -69.3474, PortsTotal: 16, PortsFree: 1},
	}, 9)
	if err != nil {
		t.Fatal(err)
	}
	h := routes(ix)

	tests := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/health", "", 200},
		{"GET", "/", "", 200},
		{"GET", "/nope", "", 404},
		{"GET", "/nearest?lat=10.068&lng=-69.347", "", 200},
		{"GET", "/nearest?lat=abc&lng=-69.347", "", 400},
		{"GET", "/nearest?lat=10.068&lng=-69.347&max_km=500", "", 400},
		{"GET", "/nearest?lat=10.5&lng=-69.347", "", 404},
		{"PUT", "/naps/F01-N001/ports", `{"ports_free": 99}`, 422},
		{"PUT", "/naps/F01-N001/ports", `{}`, 400},
		{"PUT", "/naps/nope/ports", `{"ports_free": 1}`, 404},
		{"PUT", "/naps/F01-N001/ports", `{"ports_free": 0}`, 200},
		{"GET", "/nearest?lat=10.068&lng=-69.347", "", 404}, // the only NAP is now full
		{"GET", "/coverage", "", 200},
		{"GET", "/naps", "", 200},
		{"GET", "/nearest?lat=10.068&lng=-69.347&debug=1", "", 200}, // a trace even when nothing is found
	}
	for _, tc := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d (%s)", tc.method, tc.path, rec.Code, tc.want, rec.Body)
		}
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/coverage", nil))
	var fc struct {
		Features []struct {
			Geometry struct {
				Coordinates [][][2]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); err != nil || len(fc.Features) != 1 {
		t.Fatalf("coverage: %v, %d features", err, len(fc.Features))
	}
	ring := fc.Features[0].Geometry.Coordinates[0]
	if len(ring) != 7 || ring[0] != ring[6] {
		t.Fatalf("a hexagon needs 6 vertices plus the closing one, got %d", len(ring))
	}
}
