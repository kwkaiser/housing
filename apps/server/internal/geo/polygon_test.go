package geo

import (
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/housing/internal/listing"
)

func square(west, south, east, north float64) Polygon {
	return Polygon{
		Type: "Polygon",
		Coordinates: [][][]float64{{
			{west, south},
			{east, south},
			{east, north},
			{west, north},
			{west, south},
		}},
	}
}

func TestPolygonContains(t *testing.T) {
	p := square(-71.2, 42.3, -71.1, 42.4)
	for _, tc := range []struct {
		name string
		c    listing.Coordinates
		want bool
	}{
		{"inside", listing.Coordinates{Lat: 42.35, Lng: -71.15}, true},
		{"outside", listing.Coordinates{Lat: 42.5, Lng: -71.15}, false},
		{"outside longitude", listing.Coordinates{Lat: 42.35, Lng: -71.05}, false},
		{"edge", listing.Coordinates{Lat: 42.3, Lng: -71.15}, true},
		{"vertex", listing.Coordinates{Lat: 42.3, Lng: -71.2}, true},
	} {
		if got := p.Contains(tc.c); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPolygonContainsHole(t *testing.T) {
	p := square(0, 0, 10, 10)
	p.Coordinates = append(p.Coordinates, [][]float64{
		{4, 4}, {6, 4}, {6, 6}, {4, 6}, {4, 4},
	})
	if !p.Contains(listing.Coordinates{Lat: 2, Lng: 2}) {
		t.Error("point in outer ring should be inside")
	}
	if p.Contains(listing.Coordinates{Lat: 5, Lng: 5}) {
		t.Error("point in hole should be outside")
	}
}

func TestContainsAny(t *testing.T) {
	areas := []Polygon{square(0, 0, 1, 1), square(10, 10, 11, 11)}
	if !ContainsAny(areas, listing.Coordinates{Lat: 0.5, Lng: 0.5}) || !ContainsAny(areas, listing.Coordinates{Lat: 10.5, Lng: 10.5}) {
		t.Error("point in either polygon should match")
	}
	if ContainsAny(areas, listing.Coordinates{Lat: 5, Lng: 5}) {
		t.Error("point between polygons should not match")
	}
}

func TestPolygonValidate(t *testing.T) {
	if err := square(0, 0, 1, 1).Validate(); err != nil {
		t.Errorf("valid polygon: %v", err)
	}
	cases := map[string]Polygon{
		"type": {Type: "MultiPolygon", Coordinates: square(0, 0, 1, 1).Coordinates},
		"ring": {Type: "Polygon", Coordinates: [][][]float64{{{0, 0}, {1, 0}, {1, 1}}}},
		"degenerate": {Type: "Polygon", Coordinates: [][][]float64{{
			{0, 0}, {1, 0}, {1, 0}, {0, 0},
		}}},
		"unclosed": {Type: "Polygon", Coordinates: [][][]float64{{
			{0, 0}, {1, 0}, {1, 1}, {0, 1},
		}}},
		"dimensions": {Type: "Polygon", Coordinates: [][][]float64{{
			{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 0, 0},
		}}},
		"longitude": {Type: "Polygon", Coordinates: [][][]float64{{
			{0, 0}, {181, 0}, {181, 1}, {0, 0},
		}}},
		"latitude": {Type: "Polygon", Coordinates: [][][]float64{{
			{0, 0}, {1, 91}, {1, 1}, {0, 0},
		}}},
	}
	for name, p := range cases {
		if err := p.Validate(); err == nil {
			t.Errorf("%s: invalid polygon accepted", name)
		}
	}
}

func TestPolygonCloseRings(t *testing.T) {
	p := Polygon{Type: "Polygon", Coordinates: [][][]float64{{
		{0, 0}, {1, 0}, {1, 1}, {0, 1},
	}}}
	p.CloseRings()
	if err := p.Validate(); err != nil {
		t.Fatalf("closed polygon should validate: %v", err)
	}
	if ring := p.Coordinates[0]; len(ring) != 5 || ring[4][0] != 0 || ring[4][1] != 0 {
		t.Errorf("ring = %v", ring)
	}
}

func TestPolygonValidateError(t *testing.T) {
	err := Polygon{Coordinates: square(0, 0, 1, 1).Coordinates}.Validate()
	if err == nil || !strings.Contains(err.Error(), "Polygon") {
		t.Errorf("got %v", err)
	}
}
