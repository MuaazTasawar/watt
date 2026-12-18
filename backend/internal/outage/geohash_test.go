package outage

import (
	"math"
	"testing"
)

func TestEncodeKnownValues(t *testing.T) {
	cases := []struct {
		lat, lon float64
		prec     int
		want     string
	}{
		{57.64911, 10.40744, 11, "u4pruydqqvj"}, // canonical example from the geohash spec
		{0, 0, 5, "s0000"},
		{-90, -180, 3, "000"},
	}
	for _, c := range cases {
		if got := Encode(c.lat, c.lon, c.prec); got != c.want {
			t.Errorf("Encode(%v, %v, %d) = %s, want %s", c.lat, c.lon, c.prec, got, c.want)
		}
	}
}

func TestDecodeContainsPoint(t *testing.T) {
	lat, lon := 31.5204, 74.3587 // Lahore
	h := Encode(lat, lon, 7)
	b, err := Decode(h)
	if err != nil {
		t.Fatal(err)
	}
	if lat < b.LatLo || lat > b.LatHi || lon < b.LonLo || lon > b.LonHi {
		t.Fatalf("decoded box %+v does not contain (%v, %v)", b, lat, lon)
	}
	cLat, cLon := b.Center()
	if math.Abs(cLat-lat) > 0.001 || math.Abs(cLon-lon) > 0.001 {
		t.Fatalf("precision-7 center (%v, %v) too far from point", cLat, cLon)
	}
}

func TestDecodeRejectsInvalid(t *testing.T) {
	if _, err := Decode("abc!"); err == nil {
		t.Fatal("expected error for invalid character")
	}
}

func TestNeighborsAreAdjacentAndDistinct(t *testing.T) {
	cell := Encode(31.5204, 74.3587, AreaPrecision)
	nb, err := Neighbors(cell)
	if err != nil {
		t.Fatal(err)
	}
	if len(nb) != 8 {
		t.Fatalf("got %d neighbours, want 8: %v", len(nb), nb)
	}
	box, _ := Decode(cell)
	seen := map[string]bool{cell: true}
	for _, n := range nb {
		if seen[n] {
			t.Fatalf("duplicate neighbour %s", n)
		}
		seen[n] = true
		nbox, _ := Decode(n)
		// Adjacent boxes touch: the gap between them is ~0 in both axes.
		gapLat := math.Max(0, math.Max(nbox.LatLo-box.LatHi, box.LatLo-nbox.LatHi))
		gapLon := math.Max(0, math.Max(nbox.LonLo-box.LonHi, box.LonLo-nbox.LonHi))
		if gapLat > 1e-9 || gapLon > 1e-9 {
			t.Errorf("neighbour %s is not adjacent to %s", n, cell)
		}
	}
}
