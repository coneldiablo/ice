package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/coneldiablo/ice/internal/pqchat"
)

// MAPPPD, Oceanites, Inc. (CC BY 4.0). PETE = Petermann Island, ADPE = Adélie.
const (
	mapppdURL              = "https://penguinmap.com/api/v1/observations/?site_id=PETE&species=ADPE&type=nests&page_size=5000"
	penguinCacheFile       = ".rechat-penguin-census.json"
	censusRefreshInterval  = 6 * time.Hour
	maxCensusResponseBytes = 2 << 20
)

type nestObservation struct {
	ID      int    `json:"id"`
	Site    string `json:"site_id"`
	Species string `json:"species_id"`
	Type    string `json:"type"`
	Season  int    `json:"season"`
	Year    int    `json:"year"`
	Date    string `json:"date"`
	Count   int64  `json:"count"`
}

func (o nestObservation) valid() bool {
	if o.ID <= 0 || o.Site != "PETE" || o.Species != "ADPE" || o.Type != "nests" ||
		o.Season <= 0 || o.Year <= 0 || o.Count <= 0 || o.Count > 1<<31-1 {
		return false
	}
	if o.Date == "" {
		return true
	}
	date, err := time.Parse(time.DateOnly, o.Date)
	return err == nil && date.Year() == o.Year
}

func (o nestObservation) compare(other nestObservation) int {
	return cmp.Or(cmp.Compare(o.Season, other.Season), cmp.Compare(o.Year, other.Year),
		cmp.Compare(o.Date, other.Date), cmp.Compare(o.ID, other.ID))
}

type penguinCensus struct {
	cachePath string
	endpoint  string
	client    *http.Client
	latest    atomic.Pointer[nestObservation]
}

func newPenguinCensus(cachePath, endpoint string) *penguinCensus {
	census := &penguinCensus{
		cachePath: cachePath,
		endpoint:  endpoint,
		client:    newPublicDataClient(),
	}
	file, err := os.Open(cachePath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Перепись MAPPPD: чтение кэша: %v", err)
		}
		return census
	}
	defer file.Close()
	var cached nestObservation
	if err := json.NewDecoder(io.LimitReader(file, 4096)).Decode(&cached); err != nil || !cached.valid() {
		log.Print("Перепись MAPPPD: кэш повреждён или содержит неподходящее наблюдение")
		return census
	}
	census.latest.Store(&cached)
	return census
}

func (c *penguinCensus) pairs() uint32 {
	if observation := c.latest.Load(); observation != nil {
		return uint32(observation.Count)
	}
	return pqchat.DefaultPenguinPairs
}

func newPublicDataClient() *http.Client {
	return &http.Client{
		Timeout: 6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func fetchPublicJSON(ctx context.Context, client *http.Client, endpoint string, limit int64, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", response.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return errors.New("ответ API превышает лимит")
	}
	return json.Unmarshal(data, target)
}

func (c *penguinCensus) refresh(ctx context.Context) error {
	var page struct {
		Next    string            `json:"next"`
		Results []nestObservation `json:"results"`
	}
	if err := fetchPublicJSON(ctx, c.client, c.endpoint, maxCensusResponseBytes, &page); err != nil {
		return err
	}
	if page.Next != "" {
		return errors.New("в API вернулся неполный набор наблюдений")
	}

	var newest nestObservation
	for _, observation := range page.Results {
		if observation.valid() && observation.compare(newest) > 0 {
			newest = observation
		}
	}
	if newest.ID == 0 {
		return errors.New("в ответе нет валидного учёта гнёзд Адели на Петермане")
	}
	if cached := c.latest.Load(); cached != nil && newest.compare(*cached) < 0 {
		return errors.New("API вернул наблюдение старее сохранённого")
	}

	c.latest.Store(&newest)
	if err := c.saveCache(newest); err != nil {
		log.Printf("Перепись MAPPPD: сохранение кэша: %v", err)
	}
	return nil
}

func (c *penguinCensus) saveCache(observation nestObservation) error {
	if c.cachePath == "" {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(c.cachePath), ".rechat-penguin-census-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(observation)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), c.cachePath)
}

func (c *penguinCensus) refreshAndReport(ctx context.Context) {
	if err := c.refresh(ctx); err != nil {
		source := "последний сохранённый учёт"
		if c.latest.Load() == nil {
			source = "резервная перепись островов Дейнджер"
		}
		log.Printf("Перепись MAPPPD недоступна (%v). Используется %s (%d гнёзд)", err, source, c.pairs())
		return
	}
	observation := c.latest.Load()
	date := observation.Date
	if date == "" {
		date = fmt.Sprint(observation.Year)
	}
	log.Printf("Перепись для ключа: %d гнёзд Адели · остров Петерман · учёт %s (Oceanites/MAPPPD)", observation.Count, date)
}

func (c *penguinCensus) poll(ctx context.Context) {
	ticker := time.NewTicker(censusRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.refreshAndReport(ctx)
		}
	}
}
