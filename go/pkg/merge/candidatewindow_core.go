package merge

import (
	"math"
)

// arcBBoxNearAnyEdge reports whether any source EDGE of pts could lie within
// stayM metres of the axis-aligned bounding box of verts.
//
// It tests edges, not points, because the corridor solver prices distance as
// an integral along each source EDGE, so an arc can be beyond stayM of every
// source vertex and still be within stayM of a long edge's interior. On
// hand-drawn plans almost every source edge is long enough to hide an arc that
// way at a 10 m radius.
//
// SOUNDNESS comes from rectsBeyond: a box CONTAINS its geometry, so the
// distance between two boxes lower-bounds the distance between what is inside
// them, and a pair the test calls "beyond" cannot hold a qualifying pair. The
// corridor's own edge pruning rests on the same argument, which is why this
// reuses that function rather than growing a second copy of the arithmetic.
//
// NO NEW CONSTANT: stayM is the caller's own radius.
func arcBBoxNearAnyEdge(verts, pts []Point, stayM float64) bool {
	if len(pts) < 2 {
		// No source edges, so no edge can be near anything. NOT a fallback to
		// a vertex test: a leg of fewer than two points has no corridor to find
		// at all — the corridor intervals are built per source EDGE and contribute
		// nothing for a leg that has none — so the honest answer is "nothing to
		// bind", and the caller's loop already refuses such an item before it
		// reaches here.
		return false
	}
	aMinLat, aMaxLat := verts[0].Lat, verts[0].Lat
	aMinLon, aMaxLon := verts[0].Lon, verts[0].Lon
	for _, v := range verts[1:] {
		aMinLat = math.Min(aMinLat, v.Lat)
		aMaxLat = math.Max(aMaxLat, v.Lat)
		aMinLon = math.Min(aMinLon, v.Lon)
		aMaxLon = math.Max(aMaxLon, v.Lon)
	}
	for i := 0; i+1 < len(pts); i++ {
		bMinLat := math.Min(pts[i].Lat, pts[i+1].Lat)
		bMaxLat := math.Max(pts[i].Lat, pts[i+1].Lat)
		bMinLon := math.Min(pts[i].Lon, pts[i+1].Lon)
		bMaxLon := math.Max(pts[i].Lon, pts[i+1].Lon)
		if !rectsBeyond(aMinLat, aMaxLat, aMinLon, aMaxLon, bMinLat, bMaxLat, bMinLon, bMaxLon, stayM) {
			return true
		}
	}
	return false
}

// windowStayRect is the AABB of a window of leg points expanded by stayM metres
// in every direction. It delegates to [walkSearchBox] so windows near a pole or
// crossing the ±180° seam widen longitude to [-180, 180] instead of excluding
// candidates on the far side of the seam. The window always has at least one point.
func windowStayRect(pts []Point, stayM float64) Bounds {
	minLat, maxLat, minLon, maxLon := walkSearchBox(pts, stayM)
	return Bounds{
		MinLat: minLat,
		MaxLat: maxLat,
		MinLon: minLon,
		MaxLon: maxLon,
	}
}
