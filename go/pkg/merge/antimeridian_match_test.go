package merge

import (
	"context"
	"math"
	"testing"
)

func TestDensifySource_AcrossAntimeridian(t *testing.T) {
	const lat = -16.8
	pts := []Point{
		{Lat: lat, Lon: 179.9998},
		{Lat: lat, Lon: -179.9998},
	}
	dpts, orig := densifySource(pts, 5.0)
	if len(dpts) < 5 {
		t.Fatalf("densifySource produced %d points, want at least 5", len(dpts))
	}
	if !orig[0] || !orig[len(orig)-1] {
		t.Fatalf("endpoints must be marked orig=true")
	}
	for i, p := range dpts {
		if p.Lon < -180 || p.Lon > 180 {
			t.Errorf("point %d lon %v outside [-180, 180]", i, p.Lon)
		}
		if math.Abs(p.Lon) < 179.99 {
			t.Errorf("point %d lon %v went the long way round the world", i, p.Lon)
		}
		if i > 0 {
			if step := HaversineMetres(dpts[i-1].Lat, dpts[i-1].Lon, p.Lat, p.Lon); step > 6.0 {
				t.Errorf("step %d->%d is %.2f m, want <= 6 m", i-1, i, step)
			}
		}
	}
}

func TestClosestPointOnSeg_AcrossAntimeridian(t *testing.T) {
	const lat = -16.8
	a := Point{Lat: lat, Lon: 179.9998}
	b := Point{Lat: lat, Lon: -179.9998}

	// Midpoint right on the 180° meridian.
	dist, frac := ClosestPointOnSeg(a.Lat, a.Lon, b.Lat, b.Lon, lat, 180.0)
	if dist > 0.1 {
		t.Errorf("midpoint at +180°: dist = %.4f m, want <= 0.1 m", dist)
	}
	if math.Abs(frac-0.5) > 1e-6 {
		t.Errorf("midpoint at +180°: t = %.9f, want 0.5", frac)
	}

	// Same point expressed as -180°.
	distNeg, fracNeg := ClosestPointOnSeg(a.Lat, a.Lon, b.Lat, b.Lon, lat, -180.0)
	if distNeg > 0.1 {
		t.Errorf("midpoint at -180°: dist = %.4f m, want <= 0.1 m", distNeg)
	}
	if math.Abs(fracNeg-0.5) > 1e-6 {
		t.Errorf("midpoint at -180°: t = %.9f, want 0.5", fracNeg)
	}

	// Probe ~2 m north and 3/4 along the segment (on the negative side).
	probeLat := lat + 2.0/MetresPerDeg
	probeLon := -179.9999
	dist, frac = ClosestPointOnSeg(a.Lat, a.Lon, b.Lat, b.Lon, probeLat, probeLon)
	if math.Abs(dist-2.0) > 0.2 {
		t.Errorf("offset probe: dist = %.4f m, want ~2.0 m", dist)
	}
	if math.Abs(frac-0.75) > 1e-4 {
		t.Errorf("offset probe: t = %.6f, want ~0.75", frac)
	}

	// bandPieces across 180° must match the whole segment within 5 m,
	// and must NOT falsely match a segment at Greenwich (lon 0°).
	p := Point{Lat: probeLat, Lon: 179.9998}
	q := Point{Lat: probeLat, Lon: -179.9998}
	t0, t1, ok, err := bandInterval(p, q, a, b, 5.0)
	if err != nil {
		t.Fatalf("bandInterval across 180°: %v", err)
	}
	if !ok || t0 != 0 || t1 != 1 {
		t.Errorf("bandInterval across 180° = (%v, %v, %v), want (0, 1, true)", t0, t1, ok)
	}

	_, _, falseHit, err := bandInterval(p, q, Point{Lat: lat, Lon: -0.0001}, Point{Lat: lat, Lon: 0.0001}, 5.0)
	if err != nil {
		t.Fatalf("bandInterval vs Greenwich: %v", err)
	}
	if falseHit {
		t.Errorf("bandInterval falsely matched antimeridian edge against Greenwich edge")
	}
}

func TestBoxDistM_And_ChunkBeyond_AcrossAntimeridian(t *testing.T) {
	cosMin := math.Cos(0)
	// Box just west of +180°, probe just east of -180°: 0.0002° (~22.2 m) apart.
	d := boxDistM(0, -179.9999, 0, 0, 179.9995, 179.9999, cosMin)
	if d > 25 || d < 18 {
		t.Errorf("boxDistM across 180° = %.2f m, want ~22.2 m", d)
	}

	// Seam-straddling box [-179.999, 179.999] with probe at 180.0 must return 0 (valid lower bound).
	if dStraddle := boxDistM(0, 180.0, 0, 0, -179.999, 179.999, cosMin); dStraddle != 0 {
		t.Errorf("boxDistM for seam-straddling box = %.2f m, want 0", dStraddle)
	}

	// PreppedCandidate chunkBeyond and projectRangeCeil must not reject a probe
	// sitting right on a seam-crossing edge.
	pc := prepCandidates([]CanonArc{{
		ID: 1,
		Vertices: []Point{
			{Lat: 0, Lon: 179.9998},
			{Lat: 0, Lon: -179.9998},
		},
	}})[0]
	if pc.chunkBeyond(0, 0, 180.0, 1.0) {
		t.Errorf("chunkBeyond falsely rejected probe on seam-crossing chunk")
	}
	_, projDist, _, plon, ok := pc.projectRangeCeil(0, 180.0, 0, pc.Total, 1.0)
	if !ok || projDist > 0.1 {
		t.Errorf("projectRangeCeil at 180° = (ok=%v, dist=%.4f m), want (true, <=0.1 m)", ok, projDist)
	}
	if plon < -180 || plon > 180 || math.Abs(plon) < 179.99 {
		t.Errorf("projectRangeCeil plon = %v, want near ±180°", plon)
	}
}

func TestRectsBeyond_AcrossAntimeridian(t *testing.T) {
	// Adjacent boxes on opposite sides of ±180° are 0° apart.
	if rectsBeyond(0, 0, 179.9, 180.0, 0, 0, -180.0, -179.9, 1.0) {
		t.Errorf("rectsBeyond rejected touching antimeridian boxes [179.9,180] and [-180,-179.9]")
	}
	if rectsBeyond(0, 0, -180.0, -179.9, 0, 0, 179.9, 180.0, 1.0) {
		t.Errorf("rectsBeyond rejected touching antimeridian boxes (reversed order)")
	}

	// Boxes separated by 0.1° (~11.1 km at equator) across 180°.
	if !rectsBeyond(0, 0, 179.9, 179.95, 0, 0, -179.95, -179.9, 15.0) {
		t.Errorf("rectsBeyond failed to reject boxes 11 km apart at 15 m margin")
	}
	if rectsBeyond(0, 0, 179.9, 179.95, 0, 0, -179.95, -179.9, 15000.0) {
		t.Errorf("rectsBeyond falsely rejected boxes 11 km apart at 15 km margin")
	}

	// Seam-straddling box [-179.99, 179.99] must not be rejected against [179.995, 180].
	if rectsBeyond(0, 0, -179.99, 179.99, 0, 0, 179.995, 180.0, 1.0) {
		t.Errorf("rectsBeyond falsely rejected seam-straddling box")
	}
}

func TestWindowStayRect_AcrossAntimeridian(t *testing.T) {
	b := windowStayRect([]Point{
		{Lat: -16.8, Lon: 179.9999},
		{Lat: -16.8, Lon: -179.9999},
	}, 20.0)
	if b.MinLon != -180 || b.MaxLon != 180 {
		t.Errorf("windowStayRect across 180° lon = [%v, %v], want [-180, 180]", b.MinLon, b.MaxLon)
	}
}

func TestCanonEdgeDistSqRegimes_AcrossAntimeridian(t *testing.T) {
	const lat = -16.8
	a := Point{Lat: lat, Lon: 179.9998}
	b := Point{Lat: lat, Lon: -179.9998}
	p := Point{Lat: lat + 2.0/MetresPerDeg, Lon: 179.9998}
	q := Point{Lat: lat + 2.0/MetresPerDeg, Lon: -179.9998}

	pieces, n, err := canonEdgeDistSqRegimes(a, b, p, q)
	if err != nil {
		t.Fatalf("canonEdgeDistSqRegimes: %v", err)
	}
	if n == 0 {
		t.Fatalf("canonEdgeDistSqRegimes returned 0 pieces")
	}
	found := false
	for i := 0; i < n; i++ {
		pc := pieces[i]
		if pc.Lo <= 0.5 && 0.5 <= pc.Hi && pc.Hi > pc.Lo {
			dSq, err := pc.distSqSquares(0.5)
			if err != nil {
				t.Fatalf("distSqSquares: %v", err)
			}
			d := math.Sqrt(dSq)
			if math.Abs(d-2.0) > 0.2 {
				t.Errorf("canonEdgeDistSqRegimes midpoint dist = %.4f m, want ~2.0 m", d)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("no non-degenerate regime covered u=0.5: %+v", pieces[:n])
	}
}

func TestMerge_AcrossAntimeridian_NoDuplicateArcs(t *testing.T) {
	const lat = -16.8
	makeLeg := func(latOffsetM float64) []Point {
		dLat := latOffsetM / MetresPerDeg
		pts := make([]Point, 11)
		for i := range pts {
			lon := wrapLon(179.998 + float64(i)*0.0004)
			pts[i] = Point{Lat: lat + dLat, Lon: lon}
		}
		return pts
	}

	canon, err := newMemCanon(MemCanonSnapshot{NextNodeID: 1, NextArcID: 1})
	if err != nil {
		t.Fatalf("newMemCanon: %v", err)
	}
	ctx := context.Background()

	res1, err := addLeg(ctx, canon, makeLeg(0), LegOptions{FillElevation: NoFill, Label: "leg1"})
	if err != nil {
		t.Fatalf("addLeg 1: %v", err)
	}
	if len(res1.Pieces) == 0 {
		t.Fatalf("leg 1 committed no pieces")
	}
	snap1, err := canon.Snapshot()
	if err != nil {
		t.Fatalf("snapshot 1: %v", err)
	}
	arcsAfter1 := len(snap1.Arcs)

	res2, err := addLeg(ctx, canon, makeLeg(2.0), LegOptions{FillElevation: NoFill, Label: "leg2"})
	if err != nil {
		t.Fatalf("addLeg 2: %v", err)
	}
	snap2, err := canon.Snapshot()
	if err != nil {
		t.Fatalf("snapshot 2: %v", err)
	}
	arcsAfter2 := len(snap2.Arcs)
	if arcsAfter2 != arcsAfter1 {
		t.Errorf("duplicate arcs created across 180°: arcs went from %d to %d (leg1=%v, leg2=%v)",
			arcsAfter1, arcsAfter2, res1.Pieces, res2.Pieces)
	}
	for _, a := range snap2.Arcs {
		for _, p := range a.Polyline {
			if p.Lon < -180 || p.Lon > 180 || math.Abs(p.Lon) < 179.9 {
				t.Errorf("arc %d pip lon %v went the long way round", a.ID, p.Lon)
			}
		}
	}
}
