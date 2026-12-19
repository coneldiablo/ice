package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coneldiablo/ice/internal/pqchat"
)

func TestPetermannWindExpiresAfterAPIOutage(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 31, 0, 0, time.UTC)
	var offline atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"current":{"time":"2026-12-11T15:30","wind_speed_10m":9.8,"wind_direction_10m":232}}`)
	}))
	defer api.Close()

	wind := newPetermannWind(api.URL)
	if got := wind.snapshot(now); got != (pqchat.Wind{}) {
		t.Fatalf("unexpected initial wind %+v", got)
	}
	if err := wind.refresh(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	want := pqchat.Wind{SampleUTC: now.Add(-time.Minute), SpeedTenths: 98, Direction: 232}
	if got := wind.snapshot(now); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	offline.Store(true)
	if err := wind.refresh(t.Context(), now.Add(time.Hour)); err == nil {
		t.Fatal("expected offline API error")
	}
	if got := wind.snapshot(now.Add(time.Hour)); got != want {
		t.Fatalf("recent sample was lost after failed refresh: %+v", got)
	}
	if got := wind.snapshot(now.Add(3 * time.Hour)); got != (pqchat.Wind{}) {
		t.Fatalf("expired sample was accepted: %+v", got)
	}
}
