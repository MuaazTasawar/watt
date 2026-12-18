// Package outage detects grid outages from telemetry and user reports,
// aggregates them by neighbourhood, and predicts the probability of
// load-shedding for each upcoming hour.
package outage

import (
	"errors"
	"strings"
)

// Geohash cells group homes into neighbourhoods without storing exact
// locations in shared queries. Precision 5 ≈ 4.9 km × 4.9 km (narrower east-
// west away from the equator) — roughly one distribution feeder area.
const (
	AreaPrecision = 5
	HomePrecision = 7 // stored on homes (≈150 m); must match migration 005
)

const base32 = "0123456789bcdefghjkmnpqrstuvwxyz"

// Encode returns the geohash of (lat, lon) with the given number of characters.
// It is kept bit-for-bit identical to the geohash_encode() SQL function.
func Encode(lat, lon float64, precision int) string {
	latLo, latHi := -90.0, 90.0
	lonLo, lonHi := -180.0, 180.0
	var sb strings.Builder
	even := true
	bits, ch := 0, 0
	for sb.Len() < precision {
		if even {
			mid := (lonLo + lonHi) / 2
			if lon >= mid {
				ch = ch*2 + 1
				lonLo = mid
			} else {
				ch *= 2
				lonHi = mid
			}
		} else {
			mid := (latLo + latHi) / 2
			if lat >= mid {
				ch = ch*2 + 1
				latLo = mid
			} else {
				ch *= 2
				latHi = mid
			}
		}
		even = !even
		bits++
		if bits == 5 {
			sb.WriteByte(base32[ch])
			bits, ch = 0, 0
		}
	}
	return sb.String()
}

// Box is a geohash cell's bounds.
type Box struct {
	LatLo, LatHi, LonLo, LonHi float64
}

// Center returns the middle of the cell.
func (b Box) Center() (lat, lon float64) {
	return (b.LatLo + b.LatHi) / 2, (b.LonLo + b.LonHi) / 2
}

// Decode returns the bounding box of a geohash.
func Decode(hash string) (Box, error) {
	b := Box{-90, 90, -180, 180}
	even := true
	for i := 0; i < len(hash); i++ {
		idx := strings.IndexByte(base32, hash[i])
		if idx < 0 {
			return Box{}, errors.New("invalid geohash character")
		}
		for bit := 4; bit >= 0; bit-- {
			on := idx>>bit&1 == 1
			if even {
				mid := (b.LonLo + b.LonHi) / 2
				if on {
					b.LonLo = mid
				} else {
					b.LonHi = mid
				}
			} else {
				mid := (b.LatLo + b.LatHi) / 2
				if on {
					b.LatLo = mid
				} else {
					b.LatHi = mid
				}
			}
			even = !even
		}
	}
	return b, nil
}

// Neighbors returns the 8 cells surrounding hash (fewer at the poles).
func Neighbors(hash string) ([]string, error) {
	b, err := Decode(hash)
	if err != nil {
		return nil, err
	}
	lat, lon := b.Center()
	dLat, dLon := b.LatHi-b.LatLo, b.LonHi-b.LonLo
	seen := map[string]bool{hash: true}
	var out []string
	for _, dy := range []float64{-1, 0, 1} {
		for _, dx := range []float64{-1, 0, 1} {
			if dx == 0 && dy == 0 {
				continue
			}
			nlat := lat + dy*dLat
			if nlat > 90 || nlat < -90 {
				continue
			}
			nlon := lon + dx*dLon
			if nlon > 180 {
				nlon -= 360
			} else if nlon < -180 {
				nlon += 360
			}
			n := Encode(nlat, nlon, len(hash))
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out, nil
}
