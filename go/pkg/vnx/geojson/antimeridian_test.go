package geojson

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/dave/vnx/go/pkg/vnx"
)

func TestSignedArea_AcrossAntimeridian(t *testing.T) {
	// Small 0.2° × 1° square straddling 180°.
	ccwRing := []vnx.Position{
		pos(179.9, 0, nil),
		pos(-179.9, 0, nil),
		pos(-179.9, 1, nil),
		pos(179.9, 1, nil),
	}
	cwRing := []vnx.Position{
		pos(179.9, 0, nil),
		pos(179.9, 1, nil),
		pos(-179.9, 1, nil),
		pos(-179.9, 0, nil),
	}
	if a := signedArea(closedOf(ccwRing)); a <= 0 {
		t.Errorf("CCW ring across 180° measured %v, want positive", a)
	}
	if a := signedArea(closedOf(cwRing)); a >= 0 {
		t.Errorf("CW ring across 180° measured %v, want negative", a)
	}

	// ringFor must normalise the CW antimeridian ring to CCW, matching the CCW ring.
	gotCCW, ok := ringFor(ccwRing)
	if !ok {
		t.Fatal("ringFor(ccwRing) returned ok=false")
	}
	gotCW, ok := ringFor(cwRing)
	if !ok {
		t.Fatal("ringFor(cwRing) returned ok=false")
	}
	if len(gotCCW) != len(gotCW) {
		t.Fatalf("ring lengths differ: ccw=%d cw=%d", len(gotCCW), len(gotCW))
	}
	for i := range gotCCW {
		if gotCCW[i] != gotCW[i] {
			t.Errorf("pos %d differs: ccw=%+v cw=%+v", i, gotCCW[i], gotCW[i])
		}
	}
}

func TestEmit_LineString_SplitsAtAntimeridian(t *testing.T) {
	ele1, ele2 := 100.0, 200.0
	doc := &vnx.Document{
		Plans: []vnx.Plan{plan(vnx.Plan{Name: "fiji-plan"},
			lineArc{Pips: []vnx.Position{pos(179.9, -16.8, &ele1), pos(-179.9, -16.6, &ele2)}},
		)},
	}
	out, report := writeDoc(t, doc)
	if report.Emitted != 1 {
		t.Fatalf("Emitted = %d, want 1", report.Emitted)
	}
	if probs := validate([]byte(out)); len(probs) > 0 {
		t.Fatalf("RFC 7946 validation failed: %v\n%s", probs, out)
	}

	var fc struct {
		Features []struct {
			Geometry struct {
				Type        string        `json:"type"`
				Coordinates [][][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal([]byte(out), &fc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	g := fc.Features[0].Geometry
	if g.Type != "MultiLineString" {
		t.Fatalf("geometry type = %q, want MultiLineString", g.Type)
	}
	if len(g.Coordinates) != 2 {
		t.Fatalf("parts = %d, want 2", len(g.Coordinates))
	}
	// Part 0 ends at [180, -16.7, 150]; part 1 starts at [-180, -16.7, 150].
	p0End := g.Coordinates[0][len(g.Coordinates[0])-1]
	p1Start := g.Coordinates[1][0]
	if p0End[0] != 180 || math.Abs(p0End[1]-(-16.7)) > 1e-6 || math.Abs(p0End[2]-150) > 1e-3 {
		t.Errorf("part 0 end = %v, want [180, -16.7, 150]", p0End)
	}
	if p1Start[0] != -180 || math.Abs(p1Start[1]-(-16.7)) > 1e-6 || math.Abs(p1Start[2]-150) > 1e-3 {
		t.Errorf("part 1 start = %v, want [-180, -16.7, 150]", p1Start)
	}
	assertNoAntimeridianJump(t, g.Coordinates)
}

func TestEmit_MultiLineString_SplitsAtAntimeridian(t *testing.T) {
	doc := &vnx.Document{
		Tracks: []vnx.Track{{
			Name: "fiji-track",
			Segments: []vnx.Segment{
				{Pips: []vnx.Position{pos(-179.9, -16.8, nil), pos(179.9, -16.8, nil)}},
				{Pips: []vnx.Position{pos(10, 20, nil), pos(11, 21, nil)}},
			},
		}},
	}
	out, _ := writeDoc(t, doc)
	if probs := validate([]byte(out)); len(probs) > 0 {
		t.Fatalf("RFC 7946 validation failed: %v\n%s", probs, out)
	}

	var fc struct {
		Features []struct {
			Geometry struct {
				Type        string        `json:"type"`
				Coordinates [][][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal([]byte(out), &fc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	g := fc.Features[0].Geometry
	if g.Type != "MultiLineString" {
		t.Fatalf("geometry type = %q, want MultiLineString", g.Type)
	}
	if len(g.Coordinates) != 3 {
		t.Fatalf("parts = %d, want 3 (2 split + 1 normal)", len(g.Coordinates))
	}
	assertNoAntimeridianJump(t, g.Coordinates)
}

func TestEmit_Polygon_SplitsAtAntimeridian_BothWindings(t *testing.T) {
	ccw := []vnx.Position{
		pos(179.9, 0, nil),
		pos(-179.9, 0, nil),
		pos(-179.9, 1, nil),
		pos(179.9, 1, nil),
	}
	cw := []vnx.Position{
		pos(179.9, 0, nil),
		pos(179.9, 1, nil),
		pos(-179.9, 1, nil),
		pos(-179.9, 0, nil),
	}
	outCCW, _ := writeDoc(t, &vnx.Document{Areas: []vnx.Area{{Name: "a", Polygon: ccw}}})
	outCW, _ := writeDoc(t, &vnx.Document{Areas: []vnx.Area{{Name: "a", Polygon: cw}}})
	if outCCW != outCW {
		t.Errorf("CW and CCW antimeridian polygons produced different GeoJSON:\nccw: %s\ncw:  %s", outCCW, outCW)
	}
	if probs := validate([]byte(outCCW)); len(probs) > 0 {
		t.Fatalf("RFC 7946 validation failed: %v\n%s", probs, outCCW)
	}

	var fc struct {
		Features []struct {
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates [][][][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal([]byte(outCCW), &fc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	g := fc.Features[0].Geometry
	if g.Type != "MultiPolygon" {
		t.Fatalf("geometry type = %q, want MultiPolygon", g.Type)
	}
	if len(g.Coordinates) != 2 {
		t.Fatalf("polygons = %d, want 2", len(g.Coordinates))
	}
	for _, poly := range g.Coordinates {
		assertNoAntimeridianJump(t, poly)
	}
}

func assertNoAntimeridianJump(t *testing.T, lines [][][]float64) {
	t.Helper()
	for li, line := range lines {
		for i := 0; i+1 < len(line); i++ {
			if math.Abs(line[i+1][0]-line[i][0]) > 180 {
				t.Errorf("line %d edge %d->%d still crosses 180°: %v -> %v", li, i, i+1, line[i], line[i+1])
			}
		}
	}
}

func TestEmit_LineString_SeamOppositeSignsNoNaN(t *testing.T) {
	cases := []struct {
		name string
		pips []vnx.Position
	}{
		{
			name: "+180_to_-180_diff_lat",
			pips: []vnx.Position{pos(180, -16.8, nil), pos(-180, -16.6, nil)},
		},
		{
			name: "-180_to_+180_diff_lat",
			pips: []vnx.Position{pos(-180, -16.8, nil), pos(180, -16.6, nil)},
		},
		{
			name: "through_seam_opposite_signs",
			pips: []vnx.Position{
				pos(179.9, -16.9, nil),
				pos(180, -16.8, nil),
				pos(-180, -16.6, nil),
				pos(-179.9, -16.5, nil),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := splitAntimeridianLine(tc.pips)
			for pi, part := range parts {
				for vi, p := range part {
					if math.IsNaN(p.Lon) || math.IsInf(p.Lon, 0) || math.IsNaN(p.Lat) || math.IsInf(p.Lat, 0) {
						t.Fatalf("part %d vertex %d has non-finite coord: %+v", pi, vi, p)
					}
				}
			}
			doc := &vnx.Document{
				Plans: []vnx.Plan{plan(vnx.Plan{Name: tc.name}, lineArc{Pips: tc.pips})},
			}
			out, report := writeDoc(t, doc)
			if report.Emitted != 1 {
				t.Fatalf("Emitted = %d, want 1", report.Emitted)
			}
			if probs := validate([]byte(out)); len(probs) > 0 {
				t.Fatalf("RFC 7946 validation failed: %v\n%s", probs, out)
			}
			var raw any
			if err := json.Unmarshal([]byte(out), &raw); err != nil {
				t.Fatalf("invalid JSON output: %v\n%s", err, out)
			}
		})
	}
}
