package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/coneldiablo/ice/internal/pqchat"
)

func TestPenguinCensusCachesNewestObservation(t *testing.T) {
	cache := filepath.Join(t.TempDir(), penguinCacheFile)
	var unavailable atomic.Bool
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		writeNestObservations(w,
			testObservation(11, 2025, "2025-12-15", 170),
			testObservation(9, 2023, "2023-01-05", 210),
			testObservation(10, 2025, "2025-12-14", 230),
			testObservation(15, 2026, "2026-12-01", 0),
		)
	}))
	defer source.Close()

	census := newPenguinCensus(cache, source.URL)
	if got := census.pairs(); got != pqchat.DefaultPenguinPairs {
		t.Fatalf("cold start: got %d, want the built-in fallback", got)
	}
	if err := census.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := census.pairs(); got != 170 {
		t.Fatalf("got %d, want newest valid count 170", got)
	}

	unavailable.Store(true)
	restarted := newPenguinCensus(cache, source.URL)
	if err := restarted.refresh(t.Context()); err == nil {
		t.Fatal("expected offline API error")
	}
	if got := restarted.pairs(); got != 170 {
		t.Fatalf("offline restart: got %d, want cached count 170", got)
	}
}

func testObservation(id, year int, date string, count int64) nestObservation {
	return nestObservation{
		ID: id, Site: "PETE", Species: "ADPE", Type: "nests",
		Season: year, Year: year, Date: date, Count: count,
	}
}

func writeNestObservations(w http.ResponseWriter, observations ...nestObservation) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Results []nestObservation `json:"results"`
	}{Results: observations})
}
