package merge

import "testing"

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
	// The end point is at 179.99955; its target is on the other side.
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
		if d := HaversineMetres(got[i].Lat, got[i].Lon, rev[i].Lat, rev[i].Lon); d > 60 {
			t.Errorf("end warp: point %d moved %.0f m, want at most 60 m", i, d)
		}
	}
	if got[last].Lat != end.Lat || got[last].Lon != end.Lon {
		t.Errorf("end = (%v,%v), want the target (%v,%v)", got[last].Lat, got[last].Lon, end.Lat, end.Lon)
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
