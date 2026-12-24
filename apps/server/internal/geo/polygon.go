package geo

import (
	"errors"
	"fmt"
	"math"

	"git.kwkaiser.io/kwkaiser/housing/internal/listing"
)

type Polygon struct {
	Type        string        `json:"type" enum:"Polygon" jsonschema:"GeoJSON geometry type, always Polygon" doc:"GeoJSON geometry type, always Polygon"`
	Coordinates [][][]float64 `json:"coordinates" jsonschema:"One or more closed linear rings of [longitude, latitude] pairs; the first ring is the outer boundary" doc:"One or more closed linear rings of [longitude, latitude] pairs; the first ring is the outer boundary"`
}

func (p *Polygon) CloseRings() {
	for i, ring := range p.Coordinates {
		if len(ring) < 3 {
			continue
		}
		first, last := ring[0], ring[len(ring)-1]
		if len(first) == 2 && len(last) == 2 && (first[0] != last[0] || first[1] != last[1]) {
			p.Coordinates[i] = append(ring, []float64{first[0], first[1]})
		}
	}
}

func (p Polygon) Validate() error {
	if p.Type != "Polygon" {
		return fmt.Errorf("type must be Polygon")
	}
	if len(p.Coordinates) == 0 {
		return errors.New("at least one ring is required")
	}
	for i, ring := range p.Coordinates {
		if len(ring) < 4 {
			return fmt.Errorf("ring %d needs at least 3 points plus a closing point", i+1)
		}
		unique := map[[2]float64]bool{}
		for j, pt := range ring {
			if len(pt) != 2 {
				return fmt.Errorf("ring %d point %d must be [longitude, latitude]", i+1, j+1)
			}
			lng, lat := pt[0], pt[1]
			if math.IsNaN(lng) || math.IsInf(lng, 0) || math.IsNaN(lat) || math.IsInf(lat, 0) {
				return fmt.Errorf("ring %d point %d has a non-finite coordinate", i+1, j+1)
			}
			if lng < -180 || lng > 180 {
				return fmt.Errorf("ring %d point %d longitude %g is outside -180..180", i+1, j+1, lng)
			}
			if lat < -90 || lat > 90 {
				return fmt.Errorf("ring %d point %d latitude %g is outside -90..90", i+1, j+1, lat)
			}
			if j < len(ring)-1 {
				unique[[2]float64{lng, lat}] = true
			}
		}
		first, last := ring[0], ring[len(ring)-1]
		if first[0] != last[0] || first[1] != last[1] {
			return fmt.Errorf("ring %d must be closed", i+1)
		}
		if len(unique) < 3 {
			return fmt.Errorf("ring %d needs at least 3 distinct points", i+1)
		}
	}
	return nil
}

func (p Polygon) Contains(c listing.Coordinates) bool {
	if p.Type != "Polygon" {
		return false
	}
	inside := false
	for _, ring := range p.Coordinates {
		if len(ring) < 4 {
			continue
		}
		in, boundary := pointInRing(ring, c.Lng, c.Lat)
		if boundary {
			return true
		}
		if in {
			inside = !inside
		}
	}
	return inside
}

func ContainsAny(areas []Polygon, c listing.Coordinates) bool {
	for _, a := range areas {
		if a.Contains(c) {
			return true
		}
	}
	return false
}

func pointInRing(ring [][]float64, x, y float64) (inside, boundary bool) {
	for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
		xi, yi := ring[i][0], ring[i][1]
		xj, yj := ring[j][0], ring[j][1]
		if pointOnSegment(x, y, xi, yi, xj, yj) {
			return false, true
		}
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside, false
}

func pointOnSegment(x, y, x1, y1, x2, y2 float64) bool {
	cross := (x-x1)*(y2-y1) - (y-y1)*(x2-x1)
	if math.Abs(cross) > 1e-9 {
		return false
	}
	return x >= math.Min(x1, x2)-1e-9 && x <= math.Max(x1, x2)+1e-9 && y >= math.Min(y1, y2)-1e-9 && y <= math.Max(y1, y2)+1e-9
}
