package merge

import (
	"context"
	"math"
	"testing"
)

func crossingSnapshot(t *testing.T, d *MemCanon) (MemCanonSnapshot, map[NodeID]int) {
	t.Helper()
	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	deg := make(map[NodeID]int, len(snap.Nodes))
	for _, a := range snap.Arcs {
		deg[a.StartNodeID]++
		deg[a.EndNodeID]++
	}
	return snap, deg
}

func crossingNodesWithDegree(snap MemCanonSnapshot, deg map[NodeID]int, want int) []Node {
	var out []Node
	for _, n := range snap.Nodes {
		if deg[n.ID] == want {
			out = append(out, n)
		}
	}
	return out
}

func TestCrossing_CleanXCrossingMintsDegree4Node(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})
	addTestLeg(t, ctx, d, "ns", []Point{mPt(500, -500), mPt(500, 500)})

	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 4 {
		t.Fatalf("arcs = %d, want 4", len(snap.Arcs))
	}
	if len(committedArcs(t, ctx, d)) != 4 {
		t.Fatalf("committedArcs = %d, want 4", len(committedArcs(t, ctx, d)))
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5", len(snap.Nodes))
	}

	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 1 {
		t.Fatalf("degree-4 nodes = %d, want 1", len(deg4))
	}
	want := mPt(500, 0)
	if dist := HaversineMetres(deg4[0].Lat, deg4[0].Lon, want.Lat, want.Lon); dist > 1.0 {
		t.Fatalf("degree-4 node is %.3f m from (500, 0), want <= 1 m", dist)
	}
}

func TestCrossing_SharedVertexCrossingMintsOnce(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(500, 0), mPt(1000, 0)})
	addTestLeg(t, ctx, d, "ns", []Point{mPt(500, -500), mPt(500, 0), mPt(500, 500)})

	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 4 {
		t.Fatalf("arcs = %d, want 4", len(snap.Arcs))
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5", len(snap.Nodes))
	}
	assertNoCoincidentNodes(t, ctx, d)

	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 1 {
		t.Fatalf("degree-4 nodes = %d, want 1", len(deg4))
	}
	want := mPt(500, 0)
	if dist := HaversineMetres(deg4[0].Lat, deg4[0].Lon, want.Lat, want.Lon); dist > 1.0 {
		t.Fatalf("degree-4 node is %.3f m from (500, 0), want <= 1 m", dist)
	}
}

func TestCrossing_NearCrossedArcEndpointAdoptsNode(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "west", []Point{mPt(0, 0), mPt(500, 0)})
	addTestLeg(t, ctx, d, "east", []Point{mPt(500, 0), mPt(1000, 0)})

	before, beforeDeg := crossingSnapshot(t, d)
	if len(before.Arcs) != 2 || len(before.Nodes) != 3 {
		t.Fatalf("precondition: got %d arcs and %d nodes, want 2 arcs and 3 nodes",
			len(before.Arcs), len(before.Nodes))
	}
	wantMid := mPt(500, 0)
	var midNode Node
	foundMid := false
	for _, n := range before.Nodes {
		if HaversineMetres(n.Lat, n.Lon, wantMid.Lat, wantMid.Lon) <= 0.01 {
			midNode = n
			foundMid = true
			break
		}
	}
	if !foundMid || beforeDeg[midNode.ID] != 2 {
		t.Fatalf("precondition: expected degree-2 node at (500, 0), found=%v deg=%d", foundMid, beforeDeg[midNode.ID])
	}

	// Crossing 8 m east of the existing node at (500, 0) is inside the 15 m radius.
	addTestLeg(t, ctx, d, "ns", []Point{mPt(508, -500), mPt(508, 500)})

	after, afterDeg := crossingSnapshot(t, d)
	if len(after.Arcs) != 4 {
		t.Fatalf("arcs = %d, want 4", len(after.Arcs))
	}
	if len(after.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5 (existing node adopted)", len(after.Nodes))
	}
	if afterDeg[midNode.ID] != 4 {
		t.Fatalf("existing node %d degree = %d, want 4", midNode.ID, afterDeg[midNode.ID])
	}
	for _, n := range after.Nodes {
		if n.ID == midNode.ID {
			continue
		}
		if dist := HaversineMetres(n.Lat, n.Lon, wantMid.Lat, wantMid.Lon); dist <= EndpointWarpRadiusM {
			t.Fatalf("unexpected node %d minted %.3f m from existing node %d", n.ID, dist, midNode.ID)
		}
	}
}

func TestCrossing_MultipleCrossingsOnOneArc(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})
	addTestLeg(t, ctx, d, "s-cross", []Point{
		mPt(200, -300),
		mPt(200, 300),
		mPt(800, 300),
		mPt(800, -300),
	})

	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 6 {
		t.Fatalf("arcs = %d, want 6", len(snap.Arcs))
	}
	if len(snap.Nodes) != 6 {
		t.Fatalf("nodes = %d, want 6", len(snap.Nodes))
	}

	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 2 {
		t.Fatalf("degree-4 nodes = %d, want 2", len(deg4))
	}
	for _, target := range []struct {
		name string
		pt   Point
	}{
		{"x=200", mPt(200, 0)},
		{"x=800", mPt(800, 0)},
	} {
		matched := false
		for _, n := range deg4 {
			if HaversineMetres(n.Lat, n.Lon, target.pt.Lat, target.pt.Lon) <= 1.0 {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("no degree-4 node within 1 m of %s", target.name)
		}
	}
}

func TestCrossing_TwoCrossingsWithinRadiusOnSameArcAdoptFirst(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})
	// Crosses the east-west arc at x=500 and x=508 (8 m apart, within the 15 m radius).
	addTestLeg(t, ctx, d, "double-cross", []Point{
		mPt(300, -300),
		mPt(500, -100),
		mPt(500, 100),
		mPt(508, 100),
		mPt(508, -100),
		mPt(700, -300),
	})

	snap, _ := crossingSnapshot(t, d)
	center := mPt(500, 0)
	var nearCenter []Node
	for _, n := range snap.Nodes {
		if HaversineMetres(n.Lat, n.Lon, center.Lat, center.Lon) <= 50.0 {
			nearCenter = append(nearCenter, n)
		}
	}
	if len(nearCenter) != 1 {
		t.Fatalf("crossing nodes within 50 m of (500, 0) = %d, want 1", len(nearCenter))
	}
	for i := 0; i < len(snap.Nodes); i++ {
		for j := i + 1; j < len(snap.Nodes); j++ {
			a, b := snap.Nodes[i], snap.Nodes[j]
			if dist := HaversineMetres(a.Lat, a.Lon, b.Lat, b.Lon); dist <= EndpointWarpRadiusM {
				t.Fatalf("nodes %d and %d are %.3f m apart, want > %.1f m", a.ID, b.ID, dist, EndpointWarpRadiusM)
			}
		}
	}
}

func TestCrossing_DivergenceCrossingSplitsNonRiddenTail(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})
	addTestLeg(t, ctx, d, "diverge-cross", []Point{
		mPt(0, 0),
		mPt(400, 0),
		mPt(450, 80),
		mPt(600, 80),
		mPt(600, -200),
	})

	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 5 {
		t.Fatalf("arcs = %d, want 5", len(snap.Arcs))
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5", len(snap.Nodes))
	}

	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 1 {
		t.Fatalf("degree-4 nodes = %d, want 1", len(deg4))
	}
	want := mPt(600, 0)
	if dist := HaversineMetres(deg4[0].Lat, deg4[0].Lon, want.Lat, want.Lon); dist > 1.0 {
		t.Fatalf("degree-4 node is %.3f m from (600, 0), want <= 1 m", dist)
	}
}

func TestCrossing_AntimeridianXCrossing(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{
		{Lat: 0, Lon: 179.95},
		{Lat: 0, Lon: -179.95},
	})
	addTestLeg(t, ctx, d, "ns", []Point{
		{Lat: -0.05, Lon: 179.99},
		{Lat: 0.05, Lon: 179.99},
	})

	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 4 {
		t.Fatalf("arcs = %d, want 4", len(snap.Arcs))
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5", len(snap.Nodes))
	}

	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 1 {
		t.Fatalf("degree-4 nodes = %d, want 1", len(deg4))
	}
	if math.Abs(deg4[0].Lat) > 0.01 {
		t.Fatalf("crossing node lat = %.6f, want within 0.01 of 0", deg4[0].Lat)
	}
	if math.Abs(deg4[0].Lon-179.99) > 0.01 {
		t.Fatalf("crossing node lon = %.6f, want within 0.01 of 179.99", deg4[0].Lon)
	}
}

func TestCrossing_SegIndexMatchesBruteForce(t *testing.T) {
	// Include regular segments, antimeridian-crossing segments, and an ON range
	// that must be excluded from the OFF segment index.
	pts := []Point{
		mPt(0, 0),
		mPt(200, 0),
		mPt(200, 300),
		mPt(500, 300),
		{Lat: 0.002, Lon: 179.995},
		{Lat: 0.002, Lon: -179.995},
		{Lat: -0.002, Lon: -179.995},
	}
	onRanges := []OnPieceRange{{Lo: 0, Hi: 1}}

	ix, offPts := newOffSegIndex(pts, onRanges)
	if len(offPts) == 0 {
		t.Fatal("offPts is empty, want non-empty")
	}

	queries := [][2]Point{
		{mPt(100, -100), mPt(100, 100)},             // crosses ON seg 0 only -> 0 OFF hits
		{mPt(150, 150), mPt(350, 150)},              // crosses OFF seg 1
		{mPt(400, 200), mPt(400, 400)},              // crosses OFF seg 2
		{{Lat: -0.01, Lon: 179.998}, {Lat: 0.01, Lon: 179.998}},   // crosses antimeridian OFF seg 4
		{{Lat: -0.01, Lon: -179.998}, {Lat: 0.01, Lon: -179.998}}, // crosses antimeridian OFF seg 4 on west side
		{{Lat: 0.0, Lon: 179.99}, {Lat: 0.0, Lon: -179.99}},       // antimeridian query crossing seg 5
	}

	for qIdx, q := range queries {
		var want []int
		for i := 0; i+1 < len(pts); i++ {
			if segmentIsOnCanon(onRanges, i) {
				continue
			}
			if _, _, _, _, ok := segmentCrossing(
				pts[i].Lat, pts[i].Lon, pts[i+1].Lat, pts[i+1].Lon,
				q[0].Lat, q[0].Lon, q[1].Lat, q[1].Lon,
			); ok {
				want = append(want, i)
			}
		}

		cand := ix.near(q[0].Lat, q[0].Lon, q[1].Lat, q[1].Lon)
		var got []int
		for _, i := range cand {
			if _, _, _, _, ok := segmentCrossing(
				pts[i].Lat, pts[i].Lon, pts[i+1].Lat, pts[i+1].Lon,
				q[0].Lat, q[0].Lon, q[1].Lat, q[1].Lon,
			); ok {
				got = append(got, i)
			}
		}

		if len(got) != len(want) {
			t.Fatalf("query %d: indexed crossings = %v, brute-force = %v", qIdx, got, want)
		}
		for k := range want {
			if got[k] != want[k] {
				t.Fatalf("query %d: indexed crossings = %v, brute-force = %v", qIdx, got, want)
			}
		}
	}
}

func TestCrossing_CollinearDisjointSegmentsInSameCell(t *testing.T) {
	// Two collinear, disjoint segments sharing the same 0.001-degree grid cell.
	a := Point{Lat: 51.0001, Lon: -0.0001}
	b := Point{Lat: 51.0001, Lon: -0.0003}
	c := Point{Lat: 51.0001, Lon: -0.0005}
	d := Point{Lat: 51.0001, Lon: -0.0007}

	if _, _, _, _, ok := segmentCrossing(a.Lat, a.Lon, b.Lat, b.Lon, c.Lat, c.Lon, d.Lat, d.Lon); ok {
		t.Fatal("segmentCrossing returned ok=true for collinear disjoint segments, want false")
	}

	// Overlapping collinear segments also return false (parallel/coincident are
	// handled by the follow pass, not crossing splits).
	e := Point{Lat: 51.0001, Lon: -0.0002}
	f := Point{Lat: 51.0001, Lon: -0.0006}
	if _, _, _, _, ok := segmentCrossing(a.Lat, a.Lon, b.Lat, b.Lon, e.Lat, e.Lon, f.Lat, f.Lon); ok {
		t.Fatal("segmentCrossing returned ok=true for collinear overlapping segments, want false")
	}
}

func TestCrossing_DeclineNodeInRadiusNearForeignNode(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	// Main east-west arc from (0, 0) to (1000, 0).
	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})

	// Plant a foreign node 8 m north of (500, 0) — within EndpointWarpRadiusM
	// of the future crossing at (500, 0), but not an endpoint of ew.
	foreignPt := mPt(500, 8)
	foreignID, err := d.AddNode(ctx, foreignPt.Lat, foreignPt.Lon, nil)
	if err != nil {
		t.Fatalf("AddNode foreign: %v", err)
	}

	res := addTestLeg(t, ctx, d, "ns", []Point{mPt(500, -500), mPt(500, 500)})

	if res.Crossings.Minted() != 0 {
		t.Fatalf("Crossings.Minted() = %d, want 0 near foreign node %d", res.Crossings.Minted(), foreignID)
	}
	foundDecline := false
	for _, rec := range res.Crossings.Canon {
		if rec.Outcome == CrossingDeclineNodeInRadius {
			foundDecline = true
			break
		}
	}
	if !foundDecline {
		t.Fatalf("expected CrossingDeclineNodeInRadius in report, got %+v", res.Crossings.Canon)
	}

	// Verify no node was minted within EndpointWarpRadiusM of the foreign node.
	snap, _ := crossingSnapshot(t, d)
	for _, n := range snap.Nodes {
		if n.ID == foreignID {
			continue
		}
		if dist := HaversineMetres(n.Lat, n.Lon, foreignPt.Lat, foreignPt.Lon); dist <= EndpointWarpRadiusM {
			t.Fatalf("node %d minted %.3f m from foreign node %d, want > %.1f m", n.ID, dist, foreignID, EndpointWarpRadiusM)
		}
	}
}

func TestCrossing_MintedSeamHasAdoptedFalse(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})
	res := addTestLeg(t, ctx, d, "ns", []Point{mPt(500, -500), mPt(500, 500)})

	if res.Crossings.Minted() != 1 {
		t.Fatalf("Crossings.Minted() = %d, want 1", res.Crossings.Minted())
	}
	if len(res.Joins) != 1 {
		t.Fatalf("len(res.Joins) = %d, want 1", len(res.Joins))
	}
	if res.Joins[0].Adopted {
		t.Fatalf("crossing-minted seam has Adopted=true, want false (join=%+v)", res.Joins[0])
	}
}

func TestCrossing_GPSWobbleOnRiddenStretchMintsZeroCrossings(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	// Canon east-west trail from 0 to 1000 m.
	addTestLeg(t, ctx, d, "ew", []Point{mPt(0, 0), mPt(1000, 0)})

	// Second leg follows the same trail with ±5 m lateral GPS wobble (well
	// inside the follow corridor), weaving across the canon line repeatedly.
	wobble := make([]Point, 0, 21)
	for i := 0; i <= 20; i++ {
		x := float64(i) * 50.0
		y := 5.0
		if i%2 == 1 {
			y = -5.0
		}
		if i == 0 || i == 20 {
			y = 0
		}
		wobble = append(wobble, mPt(x, y))
	}

	res := addTestLeg(t, ctx, d, "ew-wobble", wobble)
	if res.Crossings.Minted() != 0 {
		t.Fatalf("Crossings.Minted() = %d, want 0 for GPS wobble on ridden stretch (%+v)", res.Crossings.Minted(), res.Crossings.Canon)
	}
	snap, _ := crossingSnapshot(t, d)
	if len(snap.Arcs) != 1 || len(snap.Nodes) != 2 {
		t.Fatalf("got %d arcs and %d nodes, want 1 arc and 2 nodes", len(snap.Arcs), len(snap.Nodes))
	}
}

func TestCrossing_OnOffCollisionDeclinesOnCanon(t *testing.T) {
	t.Run("on_off_collision_declines_on_canon", func(t *testing.T) {
		ctx := context.Background()
		d := emptyCanon(t)

		// Pre-existing canon with two arcs crossing at (500, 0) without a node
		// at the crossing.
		arcA := addCanonArc(t, d, []Point{mPt(0, 0), mPt(1000, 0)})
		arcB := addCanonArc(t, d, []Point{mPt(500, -500), mPt(500, 500)})

		// Incoming leg rides arc A as an ON piece through (500, 0), loops away,
		// and crosses un-ridden arc B right at (500, 0) on an OFF segment.
		res := addTestLeg(t, ctx, d, "ride-a-cross-b-at-x", []Point{
			mPt(0, 0),
			mPt(500, 0),
			mPt(1000, 0),
			mPt(1000, 300),
			mPt(700, 300),
			mPt(700, 200),
			mPt(300, -200),
		})

		if res.Crossings.Minted() != 0 {
			t.Fatalf("Crossings.Minted() = %d, want 0 (%+v)", res.Crossings.Minted(), res.Crossings.Canon)
		}
		foundOnCanon := false
		for _, rec := range res.Crossings.Canon {
			if rec.ArcID == arcB && rec.Outcome == CrossingDeclineOnCanon {
				foundOnCanon = true
				break
			}
		}
		if !foundOnCanon {
			t.Fatalf("expected CrossingDeclineOnCanon on arc %d (riding arc %d), got %+v", arcB, arcA, res.Crossings.Canon)
		}

		// Arc B must remain intact and unsplit (no orphaned degree-2 node near (500, 0)).
		if _, ok, err := d.CanonArc(ctx, arcB); err != nil || !ok {
			t.Fatalf("arc %d was split or missing: ok=%v err=%v", arcB, ok, err)
		}
		snap, deg := crossingSnapshot(t, d)
		wantX := mPt(500, 0)
		for _, n := range snap.Nodes {
			if dist := HaversineMetres(n.Lat, n.Lon, wantX.Lat, wantX.Lon); dist <= 50.0 {
				t.Fatalf("unexpected node %d (deg %d) at %.3f m from (500, 0)", n.ID, deg[n.ID], dist)
			}
		}
	})

	t.Run("antipodal_antimeridian_on_segment_does_not_falsely_decline", func(t *testing.T) {
		ctx := context.Background()
		d := emptyCanon(t)

		// Direct unit check on pointToSegmentDistM: an ON segment crossing the
		// ±180° antimeridian must be ~20,000 km from (0, 0), never 0 m.
		a := Point{Lat: 0, Lon: 179.95}
		b := Point{Lat: 0, Lon: -179.95}
		if dist := pointToSegmentDistM(a, b, 0, 0); dist < 19_000_000 {
			t.Fatalf("pointToSegmentDistM((0,179.95)->(0,-179.95), (0,0)) = %.3f m, want > 19,000,000 m", dist)
		}

		// Canon arc at (0, 0) crossed by an OFF segment while the same leg also
		// carries an ON segment spanning the ±180° antimeridian.
		addCanonArc(t, d, []Point{{Lat: -0.01, Lon: 0}, {Lat: 0.01, Lon: 0}})
		pts := []Point{
			a,
			b,
			{Lat: 0, Lon: -0.01},
			{Lat: 0, Lon: 0.01},
		}
		onRanges := []OnPieceRange{{Lo: 0, Hi: 1}}
		if pointOnAnyOnPiece(pts, onRanges, 0, 0) {
			t.Fatal("pointOnAnyOnPiece returned true at (0, 0) for an antimeridian ON segment")
		}

		rep, _, err := splitCanonAtCrossings(ctx, d, pts, onRanges, nil)
		if err != nil {
			t.Fatalf("splitCanonAtCrossings: %v", err)
		}
		if rep.Minted() != 1 {
			t.Fatalf("rep.Minted() = %d, want 1 (%+v)", rep.Minted(), rep.Canon)
		}
		for _, rec := range rep.Canon {
			if rec.Outcome == CrossingDeclineOnCanon {
				t.Fatalf("unexpected CrossingDeclineOnCanon for antipodal ON segment: %+v", rec)
			}
		}
	})
}

func TestCrossing_PolarCrossing(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	// X-crossing near the North Pole at (89.99, 0): east-west segment is ~388 m
	// long and north-south segment is ~1112 m long.
	addTestLeg(t, ctx, d, "ew", []Point{
		{Lat: 89.99, Lon: -10.0},
		{Lat: 89.99, Lon: 10.0},
	})
	res := addTestLeg(t, ctx, d, "ns", []Point{
		{Lat: 89.985, Lon: 0.0},
		{Lat: 89.995, Lon: 0.0},
	})

	if res.Crossings.Minted() != 1 {
		t.Fatalf("Crossings.Minted() = %d, want 1 (%+v)", res.Crossings.Minted(), res.Crossings.Canon)
	}
	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 4 {
		t.Fatalf("arcs = %d, want 4", len(snap.Arcs))
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("nodes = %d, want 5", len(snap.Nodes))
	}
	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 1 {
		t.Fatalf("degree-4 nodes = %d, want 1", len(deg4))
	}
	if dist := HaversineMetres(deg4[0].Lat, deg4[0].Lon, 89.99, 0.0); dist > 1.0 {
		t.Fatalf("polar crossing node is %.3f m from (89.99, 0), want <= 1 m", dist)
	}
}

func TestCrossing_MultiCrossingOnLongDiagonalSegment(t *testing.T) {
	ctx := context.Background()
	d := emptyCanon(t)

	// Single ~132 km diagonal segment where latitude variation shifts segment
	// length nonlinearly between the first and second crossings.
	addTestLeg(t, ctx, d, "diag", []Point{
		{Lat: 50.0, Lon: 0.0},
		{Lat: 51.0, Lon: 1.0},
	})
	// Crosses segment 0 at u=0.75 -> (50.75, 0.75) and u=0.50 -> (50.50, 0.50).
	res := addTestLeg(t, ctx, d, "double-diag-cross", []Point{
		{Lat: 50.80, Lon: 0.70},
		{Lat: 50.70, Lon: 0.80},
		{Lat: 50.45, Lon: 0.55},
		{Lat: 50.55, Lon: 0.45},
	})

	if res.Crossings.Minted() != 2 {
		t.Fatalf("Crossings.Minted() = %d, want 2 (%+v)", res.Crossings.Minted(), res.Crossings.Canon)
	}
	snap, deg := crossingSnapshot(t, d)
	if len(snap.Arcs) != 6 {
		t.Fatalf("arcs = %d, want 6", len(snap.Arcs))
	}
	if len(snap.Nodes) != 6 {
		t.Fatalf("nodes = %d, want 6", len(snap.Nodes))
	}
	deg4 := crossingNodesWithDegree(snap, deg, 4)
	if len(deg4) != 2 {
		t.Fatalf("degree-4 nodes = %d, want 2 (deg=%v)", len(deg4), deg)
	}
	for _, target := range []struct {
		name string
		pt   Point
	}{
		{"u=0.75", Point{Lat: 50.75, Lon: 0.75}},
		{"u=0.50", Point{Lat: 50.50, Lon: 0.50}},
	} {
		matched := false
		for _, n := range deg4 {
			if HaversineMetres(n.Lat, n.Lon, target.pt.Lat, target.pt.Lon) <= 1.0 {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("no degree-4 node within 1 m of %s (%+v); got deg4=%+v", target.name, target.pt, deg4)
		}
	}
}

func TestCrossing_SegIndexAntimeridianSeamParity(t *testing.T) {
	cases := []struct {
		name  string
		pts   []Point
		query [2]Point
	}{
		{
			name: "off_at_minus_180_probed_at_plus_180",
			pts: []Point{
				{Lat: -0.01, Lon: -180.0},
				{Lat: 0.01, Lon: -180.0},
			},
			query: [2]Point{
				{Lat: 0.0, Lon: 179.99},
				{Lat: 0.0, Lon: 180.0},
			},
		},
		{
			name: "off_at_plus_180_probed_at_minus_180",
			pts: []Point{
				{Lat: -0.01, Lon: 180.0},
				{Lat: 0.01, Lon: 180.0},
			},
			query: [2]Point{
				{Lat: 0.0, Lon: -179.99},
				{Lat: 0.0, Lon: -180.0},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ix, _ := newOffSegIndex(tc.pts, nil)

			var want []int
			for i := 0; i+1 < len(tc.pts); i++ {
				if _, _, _, _, ok := segmentCrossing(
					tc.pts[i].Lat, tc.pts[i].Lon, tc.pts[i+1].Lat, tc.pts[i+1].Lon,
					tc.query[0].Lat, tc.query[0].Lon, tc.query[1].Lat, tc.query[1].Lon,
				); ok {
					want = append(want, i)
				}
			}
			if len(want) != 1 || want[0] != 0 {
				t.Fatalf("precondition: brute-force crossings = %v, want [0]", want)
			}

			cand := ix.near(tc.query[0].Lat, tc.query[0].Lon, tc.query[1].Lat, tc.query[1].Lon)
			var got []int
			for _, i := range cand {
				if _, _, _, _, ok := segmentCrossing(
					tc.pts[i].Lat, tc.pts[i].Lon, tc.pts[i+1].Lat, tc.pts[i+1].Lon,
					tc.query[0].Lat, tc.query[0].Lon, tc.query[1].Lat, tc.query[1].Lon,
				); ok {
					got = append(got, i)
				}
			}
			if len(got) != len(want) || got[0] != want[0] {
				t.Fatalf("segIndex crossings = %v (cand=%v), want brute-force %v", got, cand, want)
			}
		})
	}
}

func TestCrossing_OutAndBackCanonArcDoesNotJumpPass(t *testing.T) {
	t.Run("hairpin_3m_offset", func(t *testing.T) {
		ctx := context.Background()
		d := emptyCanon(t)

		// Out-and-back hairpin canon arc: east along y=0 from x=0 to x=500,
		// north 3 m to y=3, then west along y=3 back to x=50 (ending > 15 m
		// from the start node so AddLeg keeps it as a single open canon arc).
		addTestLeg(t, ctx, d, "hairpin", []Point{
			mPt(0, 0),
			mPt(500, 0),
			mPt(500, 3),
			mPt(50, 3),
		})

		// Cross at x=200 and x=400 across both passes.
		res := addTestLeg(t, ctx, d, "crossings", []Point{
			mPt(200, -100),
			mPt(200, 100),
			mPt(400, 100),
			mPt(400, -100),
		})

		var minted []CrossingRecord
		for _, rec := range res.Crossings.Canon {
			if rec.Outcome == CrossingMinted {
				minted = append(minted, rec)
			}
		}
		if len(minted) != 2 {
			t.Fatalf("minted crossings = %d, want 2 (%+v)", len(minted), res.Crossings.Canon)
		}

		// Total arc length = 500 + 3 + 450 = 953 m.
		// First split is at x=200 on the return pass (~803/953), second is at
		// x=400 on the return pass (~603/803) — never jumping to the outbound
		// pass (~400/803).
		wantFracs := []float64{803.0 / 953.0, 603.0 / 803.0}
		wantPts := []Point{mPt(200, 3), mPt(400, 3)}
		for i, rec := range minted {
			if math.Abs(rec.Fraction-wantFracs[i]) > 1e-3 {
				t.Fatalf("minted[%d].Fraction = %.6f, want ~%.6f (rec=%+v)", i, rec.Fraction, wantFracs[i], rec)
			}
			if dist := HaversineMetres(rec.Lat, rec.Lon, wantPts[i].Lat, wantPts[i].Lon); dist > 1.0 {
				t.Fatalf("minted[%d] is %.3f m from expected point, want <= 1 m", i, dist)
			}
		}

		// The second split's next half must be the ~200 m return segment from
		// (400, 3) to (200, 3), not a split routed through the hairpin bend.
		nextArc, ok, err := d.CanonArc(ctx, minted[1].NextHalfID)
		if err != nil || !ok {
			t.Fatalf("read second split NextHalfID %d: ok=%v err=%v", minted[1].NextHalfID, ok, err)
		}
		cum := arcCumDistM(nextArc.Vertices)
		nextLen := cum[len(cum)-1]
		if math.Abs(nextLen-200.0) > 2.0 {
			t.Fatalf("second split next half length = %.3f m, want ~200 m (verts=%+v)", nextLen, nextArc.Vertices)
		}
	})

	t.Run("coincident_out_and_back_stem", func(t *testing.T) {
		ctx := context.Background()
		d := emptyCanon(t)

		// Out-and-back canon arc with a turnaround loop whose return stem lies
		// directly on top of the outbound stem (y=0). A global nearest-point
		// projection after the first split would jump from the return pass
		// (measure 750 m) onto the coincident outbound pass (measure 350 m).
		addTestLeg(t, ctx, d, "lollipop", []Point{
			mPt(0, 0),
			mPt(500, 0),
			mPt(500, 50),
			mPt(450, 50),
			mPt(450, 0),
			mPt(100, 0),
		})

		// Cross at x=200 and x=350.
		res := addTestLeg(t, ctx, d, "double-cross", []Point{
			mPt(200, -100),
			mPt(200, 100),
			mPt(350, 100),
			mPt(350, -100),
		})

		var minted []CrossingRecord
		for _, rec := range res.Crossings.Canon {
			if rec.Outcome == CrossingMinted {
				minted = append(minted, rec)
			}
		}
		if len(minted) != 2 {
			t.Fatalf("minted crossings = %d, want 2 (%+v)", len(minted), res.Crossings.Canon)
		}

		// Total arc length = 500 + 50 + 50 + 50 + 350 = 1000 m.
		// First split on return stem at x=200: measure 900/1000 = 0.9.
		// Second split on return stem at x=350: measure 750/900 = 0.8333...
		// (jumping to the outbound stem would split at 350/900 = 0.3889).
		wantFracs := []float64{900.0 / 1000.0, 750.0 / 900.0}
		wantPts := []Point{mPt(200, 0), mPt(350, 0)}
		for i, rec := range minted {
			if math.Abs(rec.Fraction-wantFracs[i]) > 1e-3 {
				t.Fatalf("minted[%d].Fraction = %.6f, want ~%.6f (rec=%+v)", i, rec.Fraction, wantFracs[i], rec)
			}
			if dist := HaversineMetres(rec.Lat, rec.Lon, wantPts[i].Lat, wantPts[i].Lon); dist > 1.0 {
				t.Fatalf("minted[%d] is %.3f m from expected point, want <= 1 m", i, dist)
			}
		}

		// The second split's next half must be the ~150 m return segment from
		// (350, 0) to (200, 0), not a 550 m piece containing the turnaround loop.
		nextArc, ok, err := d.CanonArc(ctx, minted[1].NextHalfID)
		if err != nil || !ok {
			t.Fatalf("read second split NextHalfID %d: ok=%v err=%v", minted[1].NextHalfID, ok, err)
		}
		cum := arcCumDistM(nextArc.Vertices)
		nextLen := cum[len(cum)-1]
		if math.Abs(nextLen-150.0) > 2.0 {
			t.Fatalf("second split next half length = %.3f m, want ~150 m (verts=%+v)", nextLen, nextArc.Vertices)
		}
	})

	t.Run("self_crossing_loop_canon_arc", func(t *testing.T) {
		ctx := context.Background()
		d := emptyCanon(t)

		// Self-crossing loop canon arc: segment 0 (0,0)->(400,0) and segment 3
		// (300,100)->(300,-100) cross at (300,0) (measures 300 m and 700 m).
		addTestLeg(t, ctx, d, "self-loop", []Point{
			mPt(0, 0),
			mPt(400, 0),
			mPt(400, 100),
			mPt(300, 100),
			mPt(300, -100),
			mPt(200, -100),
		})

		// First crosses segment 4 at (250,-100) (measure 850/900), then crosses
		// the self-intersection at (300,0) (segment 3 at measure 700/850).
		res := addTestLeg(t, ctx, d, "loop-cross", []Point{
			mPt(250, -200),
			mPt(250, -50),
			mPt(350, 50),
		})

		var minted []CrossingRecord
		for _, rec := range res.Crossings.Canon {
			if rec.Outcome == CrossingMinted {
				minted = append(minted, rec)
			}
		}
		if len(minted) != 2 {
			t.Fatalf("minted crossings = %d, want 2 (%+v)", len(minted), res.Crossings.Canon)
		}

		// Second split must stay on segment 3 (~700/850 = 0.8235), never jump
		// to segment 0 (~300/850 = 0.3529).
		wantFracs := []float64{850.0 / 900.0, 700.0 / 850.0}
		wantPts := []Point{mPt(250, -100), mPt(300, 0)}
		for i, rec := range minted {
			if math.Abs(rec.Fraction-wantFracs[i]) > 1e-3 {
				t.Fatalf("minted[%d].Fraction = %.6f, want ~%.6f (rec=%+v)", i, rec.Fraction, wantFracs[i], rec)
			}
			if dist := HaversineMetres(rec.Lat, rec.Lon, wantPts[i].Lat, wantPts[i].Lon); dist > 1.0 {
				t.Fatalf("minted[%d] is %.3f m from expected point, want <= 1 m", i, dist)
			}
		}
	})
}
