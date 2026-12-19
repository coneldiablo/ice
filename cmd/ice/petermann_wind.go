package main

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coneldiablo/ice/internal/pqchat"
)

// Coordinates of PETE in MAPPPD. Open-Meteo supplies modeled wind at 10 m.
const (
	petermannWindURL    = "https://api.open-meteo.com/v1/forecast?latitude=-65.176&longitude=-64.137&current=wind_speed_10m,wind_direction_10m&wind_speed_unit=kmh&timezone=UTC"
	windRefreshInterval = 30 * time.Minute
	maxWindAge          = 2 * time.Hour
)

type petermannWind struct {
	endpoint string
	client   *http.Client
	latest   atomic.Pointer[pqchat.Wind]
}

func newPetermannWind(endpoint string) *petermannWind {
	return &petermannWind{endpoint: endpoint, client: newPublicDataClient()}
}

func (w *petermannWind) snapshot(now time.Time) pqchat.Wind {
	if wind := w.latest.Load(); wind != nil && now.Sub(wind.SampleUTC) <= maxWindAge {
		return *wind
	}
	return pqchat.Wind{}
}

func (w *petermannWind) refresh(ctx context.Context, now time.Time) error {
	var weather struct {
		Current struct {
			Time      string   `json:"time"`
			Speed     *float64 `json:"wind_speed_10m"`
			Direction *uint16  `json:"wind_direction_10m"`
		} `json:"current"`
	}
	if err := fetchPublicJSON(ctx, w.client, w.endpoint, 32<<10, &weather); err != nil {
		return err
	}
	sample, err := time.Parse("2006-01-02T15:04", weather.Current.Time)
	if err != nil || now.Sub(sample) > maxWindAge || sample.After(now.Add(20*time.Minute)) {
		return errors.New("нет свежего времени замера")
	}
	speed, direction := weather.Current.Speed, weather.Current.Direction
	if speed == nil || *speed < 0 || *speed > pqchat.MaxWindSpeedTenths/10 ||
		direction == nil || *direction > 360 {
		return errors.New("неверные параметры ветра")
	}
	if previous := w.latest.Load(); previous != nil && sample.Before(previous.SampleUTC) {
		return errors.New("прогноз старее уже полученного")
	}
	w.latest.Store(&pqchat.Wind{
		SampleUTC:   sample,
		SpeedTenths: uint16(math.Round(*speed * 10)),
		Direction:   *direction % 360,
	})
	return nil
}

func (w *petermannWind) refreshAndReport(ctx context.Context) {
	if err := w.refresh(ctx, time.Now()); err != nil {
		log.Printf("Ветер Петермана (Open-Meteo): %v", err)
		return
	}
	wind := w.latest.Load()
	log.Printf("Ветер для ключа: %.1f км/ч, %d° · %s (Open-Meteo)",
		float64(wind.SpeedTenths)/10, wind.Direction, wind.SampleUTC.Format("2006-01-02 15:04 UTC"))
}

func (w *petermannWind) poll(ctx context.Context) {
	ticker := time.NewTicker(windRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.refreshAndReport(ctx)
		}
	}
}
