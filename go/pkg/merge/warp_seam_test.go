package merge

import (
	"math"
	"testing"
)

// A leg next to the 180° line warps the short way round. The longitude
// difference between a source point and its target is taken on the
// cylinder, so a target a few metres across the line is a few metres away,
// not 360° away, and the warped points stay in [-180, 180].
func TestWarpLeg_AcrossAntimeridian_MovesShortWay(t *testing.T) {
	const lat = -16.8
	pts := make([]Point, 5)
	for i := range pts {
		pts[i] = Point{Lat: lat, Lon: wrapLon(179.99995 - float64(i)*0.0001)}
	}
	// pts[0] is at 179.99995 (and rev[last] when reversed); its target is
	// 0.0001° east, on the other side of the 180° line.
	end := &warpTarget{Lat: lat, Lon: -179.99995}
	start := &warpTarget{Lat: lat, Lon: -179.99995}
	got, _, err := warpLegEndpoints(pts, start, nil)
	if err != nil {
		t.Fatalf("warpLegEndpoints: %v", err)
	}
	for i := range got {
		if got[i].Lon < -180 || got[i].Lon > 180 {
			t.Errorf("point %d: lon %v is outside [-180, 180]", i, got[i].Lon)
		}
		if d := HaversineMetres(got[i].Lat, got[i].Lon, pts[i].Lat, pts[i].Lon); d > 60 {
			t.Errorf("point %d moved %.0f m, want at most 60 m", i, d)
		}
	}
	if got[0].Lat != start.Lat || got[0].Lon != start.Lon {
		t.Errorf("start = (%v,%v), want the target (%v,%v)", got[0].Lat, got[0].Lon, start.Lat, start.Lon)
	}

	// The same at the end of the leg: walk it the other way.
	rev := make([]Point, len(pts))
	for i := range pts {
		rev[i] = pts[len(pts)-1-i]
	}
	got, _, err = warpLegEndpoints(rev, nil, end)
	if err != nil {
		t.Fatalf("warpLegEndpoints (end): %v", err)
	}
	last := len(got) - 1
	for i := range got {
		if got[i].Lon < -180 || got[i].Lon > 180 {
			t.Errorf("end warp: point %d: lon %v is outside [-180, 180]", i, got[i].Lon)
		}
		if d := HaversineMetres(got[i].Lat, got[i].Lon, rev[i].Lat, rev[i].Lon); d > 60 {
			t.Errorf("end warp: point %d moved %.0f m, want at most 60 m", i, d)
		}
	}
	if got[last].Lat != end.Lat || got[last].Lon != end.Lon {
		t.Errorf("end = (%v,%v), want the target (%v,%v)", got[last].Lat, got[last].Lon, end.Lat, end.Lon)
	}
}

// A terminal at -180° whose target is +180° at the same latitude (and vice
// versa) is already coincident on the cylinder (vLon == 0), but must still be
// pinned bit-exact to target.Lon so checkTerminalsExact passes.
func TestWarpLeg_AntimeridianOppositeSignExact(t *testing.T) {
	const lat = -16.8
	cases := []struct {
		name      string
		srcLon    float64
		targetLon float64
	}{
		{"minus180_to_plus180", -180, 180},
		{"plus180_to_minus180", 180, -180},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/start", func(t *testing.T) {
			pts := []Point{
				{Lat: lat, Lon: tc.srcLon},
				{Lat: lat, Lon: 179.9999},
				{Lat: lat, Lon: 179.9998},
			}
			target := &warpTarget{Lat: lat, Lon: tc.targetLon}
			got, _, err := warpLegEndpoints(pts, target, nil)
			if err != nil {
				t.Fatalf("warpLegEndpoints (start): %v", err)
			}
			if math.Float64bits(got[0].Lon) != math.Float64bits(tc.targetLon) {
				t.Errorf("start lon = %v, want bit-exact %v", got[0].Lon, tc.targetLon)
			}
		})
		t.Run(tc.name+"/end", func(t *testing.T) {
			pts := []Point{
				{Lat: lat, Lon: 179.9998},
				{Lat: lat, Lon: 179.9999},
				{Lat: lat, Lon: tc.srcLon},
			}
			target := &warpTarget{Lat: lat, Lon: tc.targetLon}
			got, _, err := warpLegEndpoints(pts, nil, target)
			if err != nil {
				t.Fatalf("warpLegEndpoints (end): %v", err)
			}
			last := len(got) - 1
			if math.Float64bits(got[last].Lon) != math.Float64bits(tc.targetLon) {
				t.Errorf("end lon = %v, want bit-exact %v", got[last].Lon, tc.targetLon)
			}
		})
	}
}

// An interior boundary warp next to the 180° line also moves the short way.
func TestWarpLegAtBoundaries_AcrossAntimeridian_MovesShortWay(t *testing.T) {
	const lat = -16.8
	pts := make([]Point, 5)
	for i := range pts {
		pts[i] = Point{Lat: lat, Lon: 179.9997 + float64(i)*0.00005}
	}
	// pts[2] is at 179.9998; the target is 0.0003° east, across the line.
	b := warpBoundaryTarget{Idx: 2, Target: warpTarget{Lat: lat, Lon: -179.9999}}
	got, err := warpLegAtBoundaries(pts, []warpBoundaryTarget{b})
	if err != nil {
		t.Fatalf("warpLegAtBoundaries: %v", err)
	}
	for i := range got {
		if got[i].Lon < -180 || got[i].Lon > 180 {
			t.Errorf("point %d: lon %v is outside [-180, 180]", i, got[i].Lon)
		}
		if d := HaversineMetres(got[i].Lat, got[i].Lon, pts[i].Lat, pts[i].Lon); d > 60 {
			t.Errorf("point %d moved %.0f m, want at most 60 m", i, d)
		}
	}
	if got[2].Lon != b.Target.Lon {
		t.Errorf("boundary lon = %v, want the target %v", got[2].Lon, b.Target.Lon)
	}
}

// A split of a segment that crosses the 180° line lands on the segment, not
// on the far side of the world.
func TestSplitPolylineAtFraction_AcrossAntimeridian(t *testing.T) {
	start := Node{ID: 1, Lat: 0, Lon: 179.9998}
	end := Node{ID: 2, Lat: 0, Lon: -179.9998}
	s := SplitPolylineAtFraction(start, end, []Pip(nil), 0.5)
	if s.Lon < -180 || s.Lon > 180 {
		t.Fatalf("split lon %v is outside [-180, 180]", s.Lon)
	}
	if d := HaversineMetres(s.Lat, s.Lon, 0, 180); d > 1 {
		t.Errorf("split node (%v,%v) is %.1f m from 180°, want at most 1 m", s.Lat, s.Lon, d)
	}
}
