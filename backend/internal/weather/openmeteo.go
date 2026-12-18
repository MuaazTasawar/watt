// Package weather fetches hourly irradiance and temperature from Open-Meteo
// (free, no API key) for solar and load forecasting.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Hour is one hourly weather slot.
//
// Open-Meteo radiation values are means over the *preceding* hour, so the
// value stamped 10:00 describes 09:00-10:00. Start is normalised to the slot
// start (09:00 in that example) so it lines up with telemetry hour buckets.
type Hour struct {
	Start      time.Time `json:"start"`
	GHI        float64   `json:"ghi"`         // global horizontal irradiance, W/m²
	DNI        float64   `json:"dni"`         // direct normal irradiance, W/m²
	DHI        float64   `json:"dhi"`         // diffuse horizontal irradiance, W/m²
	TempC      float64   `json:"temp_c"`      // 2 m air temperature
	CloudCover float64   `json:"cloud_cover"` // percent
}

const cacheTTL = 30 * time.Minute

// Client is a small Open-Meteo client with retries and an in-memory cache.
// Homes in the same neighbourhood (same 0.01° cell) share cached responses.
type Client struct {
	baseURL string
	http    *http.Client

	mu    sync.Mutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	hours   []Hour
	fetched time.Time
}

func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: 15 * time.Second},
		cache:   map[string]cacheEntry{},
	}
}

type apiResponse struct {
	Error  bool   `json:"error"`
	Reason string `json:"reason"`
	Hourly struct {
		Time  []int64    `json:"time"`
		GHI   []*float64 `json:"shortwave_radiation"`
		DNI   []*float64 `json:"direct_normal_irradiance"`
		DHI   []*float64 `json:"diffuse_radiation"`
		Temp  []*float64 `json:"temperature_2m"`
		Cloud []*float64 `json:"cloud_cover"`
	} `json:"hourly"`
}

// Hourly returns weather from pastDays ago through forecastDays ahead (UTC).
func (c *Client) Hourly(ctx context.Context, lat, lon float64, pastDays, forecastDays int) ([]Hour, error) {
	key := fmt.Sprintf("%.2f,%.2f,%d,%d", lat, lon, pastDays, forecastDays)
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && time.Since(e.fetched) < cacheTTL {
		c.mu.Unlock()
		return e.hours, nil
	}
	c.mu.Unlock()

	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(lat, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(lon, 'f', 4, 64))
	q.Set("hourly", "shortwave_radiation,direct_normal_irradiance,diffuse_radiation,temperature_2m,cloud_cover")
	q.Set("past_days", strconv.Itoa(pastDays))
	q.Set("forecast_days", strconv.Itoa(forecastDays))
	q.Set("timeformat", "unixtime")
	q.Set("timezone", "GMT")
	reqURL := c.baseURL + "?" + q.Encode()

	var body []byte
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt) * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		var retry bool
		body, retry, err = c.get(ctx, reqURL)
		if err == nil || !retry {
			break
		}
	}
	if err != nil {
		return nil, err
	}

	var resp apiResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode open-meteo response: %w", err)
	}
	if resp.Error {
		return nil, fmt.Errorf("open-meteo: %s", resp.Reason)
	}
	hours := parse(resp)
	if len(hours) == 0 {
		return nil, errors.New("open-meteo returned no usable hours")
	}

	c.mu.Lock()
	c.cache[key] = cacheEntry{hours: hours, fetched: time.Now()}
	c.mu.Unlock()
	return hours, nil
}

func (c *Client) get(ctx context.Context, u string) (body []byte, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "watt-energy/1.0")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("open-meteo request: %w", err)
	}
	defer res.Body.Close()
	body, err = io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, true, err
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		return nil, true, fmt.Errorf("open-meteo: HTTP %d", res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("open-meteo: HTTP %d: %s", res.StatusCode, truncate(body, 200))
	}
	return body, false, nil
}

func parse(r apiResponse) []Hour {
	h := r.Hourly
	n := len(h.Time)
	if len(h.GHI) != n || len(h.DNI) != n || len(h.DHI) != n || len(h.Temp) != n || len(h.Cloud) != n {
		return nil
	}
	out := make([]Hour, 0, n)
	for i := 0; i < n; i++ {
		if h.GHI[i] == nil || h.DNI[i] == nil || h.DHI[i] == nil || h.Temp[i] == nil || h.Cloud[i] == nil {
			continue // model gaps at the edges of the window
		}
		out = append(out, Hour{
			Start:      time.Unix(h.Time[i], 0).UTC().Add(-time.Hour),
			GHI:        *h.GHI[i],
			DNI:        *h.DNI[i],
			DHI:        *h.DHI[i],
			TempC:      *h.Temp[i],
			CloudCover: *h.Cloud[i],
		})
	}
	return out
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "..."
	}
	return string(b)
}
