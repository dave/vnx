package merge

import (
	"math"
	"slices"
	"sort"

	"github.com/dave/vnx/go/pkg/detmath"
)

// CrossingOutcome names what the crossing-split pass decided for one detected
// intersection between an incoming leg's OFF segment and an un-ridden canon arc.
type CrossingOutcome string

const (
	// CrossingMinted means the canon arc was split at the crossing and a new
	// node was minted.
	CrossingMinted CrossingOutcome = "minted"

	// CrossingAdoptedArcEndNode means the crossing fell within
	// EndpointWarpRadiusM of one of the live canon arc's own endpoints, so no
	// split was performed and the symmetric snap will adopt that endpoint node.
	CrossingAdoptedArcEndNode CrossingOutcome = "adopted-arc-end-node"

	// CrossingDeclineNodeInRadius means some existing canon node already lies
	// within EndpointWarpRadiusM of the crossing or its previewed split
	// coordinate, so minting would violate the one-node rule.
	CrossingDeclineNodeInRadius CrossingOutcome = "node-in-radius"

	// CrossingDeclineTerminalFraction means the crossing measure fell at or
	// within measureEps of the live canon arc's endpoints or produced a
	// non-interior fraction.
	CrossingDeclineTerminalFraction CrossingOutcome = "terminal-fraction"

	// CrossingDeclineOnCanon means the crossing coordinate also lies on one of
	// this leg's ON pieces, so splitting there would disturb a ridden stretch.
	CrossingDeclineOnCanon CrossingOutcome = "on-canon"
)

// CrossingRecord is the outcome of one candidate crossing on a canon arc.
type CrossingRecord struct {
	Lat, Lon             float64
	ArcID                ArcID
	Fraction             float64
	Outcome              CrossingOutcome
	NodeID               NodeID
	PriorHalfID          ArcID
	NextHalfID           ArcID
	ConsumedParentVertex bool
	AdoptedDistM         float64
}

// CrossingReport is the crossing-split pass's full record for one leg.
type CrossingReport struct {
	Canon []CrossingRecord
}

// Minted returns how many canon arc splits minted a new node in this pass.
func (r CrossingReport) Minted() int {
	n := 0
	for _, c := range r.Canon {
		if c.Outcome == CrossingMinted {
			n++
		}
	}
	return n
}

// Adopted returns how many crossings were resolved by adopting an existing end
// node of the crossed canon arc.
func (r CrossingReport) Adopted() int {
	n := 0
	for _, c := range r.Canon {
		if c.Outcome == CrossingAdoptedArcEndNode {
			n++
		}
	}
	return n
}

const (
	segIndexCellDeg = 0.001

	// segIndexMaxCellsPerSeg caps how many grid cells a single segment can
	// expand into before it is placed in wrapSegs instead. This prevents huge
	// synthetic segments from exhausting memory while preserving exact parity
	// with a brute-force scan.
	segIndexMaxCellsPerSeg = 4096

	// onCanonCollisionDistM is the maximum distance from a crossing point to an
	// ON segment for the crossing to be declined as colliding with an ON piece.
	onCanonCollisionDistM = 1e-3
)

// segIndex is a uniform degree-grid index over a leg's OFF segments, used to
// find OFF segments whose bounding box may meet a canon segment without an
// O(N*M) scan. Segments that cross or approach the ±180° antimeridian (or span
// very many cells) live in wrapSegs and are always returned by near.
type segIndex struct {
	cells    map[[2]int][]int
	wrapSegs []int
}

func segIndexCell(deg float64) int {
	return int(math.Floor(deg / segIndexCellDeg))
}

// newOffSegIndex indexes every OFF segment i (pts[i] -> pts[i+1], where
// !segmentIsOnCanon(onRanges, i)) and returns both the index and the vertices
// belonging to those OFF segments.
func newOffSegIndex(pts []Point, onRanges []OnPieceRange) (*segIndex, []Point) {
	ix := &segIndex{
		cells: make(map[[2]int][]int),
	}
	var offPts []Point
	for i := 0; i+1 < len(pts); i++ {
		if segmentIsOnCanon(onRanges, i) {
			continue
		}
		a, b := pts[i], pts[i+1]
		offPts = append(offPts, a, b)
		if math.Abs(b.Lon-a.Lon) > 180 ||
			math.Abs(a.Lon) >= 180-segIndexCellDeg ||
			math.Abs(b.Lon) >= 180-segIndexCellDeg {
			ix.wrapSegs = append(ix.wrapSegs, i)
			continue
		}
		minLatC := segIndexCell(math.Min(a.Lat, b.Lat))
		maxLatC := segIndexCell(math.Max(a.Lat, b.Lat))
		minLonC := segIndexCell(math.Min(a.Lon, b.Lon))
		maxLonC := segIndexCell(math.Max(a.Lon, b.Lon))
		latSpan := maxLatC - minLatC + 1
		lonSpan := maxLonC - minLonC + 1
		if latSpan <= 0 || lonSpan <= 0 || int64(latSpan)*int64(lonSpan) > segIndexMaxCellsPerSeg {
			ix.wrapSegs = append(ix.wrapSegs, i)
			continue
		}
		for lc := minLatC; lc <= maxLatC; lc++ {
			for nc := minLonC; nc <= maxLonC; nc++ {
				k := [2]int{lc, nc}
				ix.cells[k] = append(ix.cells[k], i)
			}
		}
	}
	return ix, offPts
}

// near returns the sorted, deduplicated indices of all indexed OFF segments
// whose grid cells overlap the segment (aLat, aLon) -> (bLat, bLon), plus all
// wrapSegs.
func (ix *segIndex) near(aLat, aLon, bLat, bLon float64) []int {
	var out []int
	if len(ix.wrapSegs) > 0 {
		out = append(out, ix.wrapSegs...)
	}
	if len(ix.cells) == 0 {
		return out
	}

	minLatC := segIndexCell(math.Min(aLat, bLat))
	maxLatC := segIndexCell(math.Max(aLat, bLat))

	queryBox := func(minLonC, maxLonC int) {
		latSpan := maxLatC - minLatC + 1
		lonSpan := maxLonC - minLonC + 1
		if latSpan <= 0 || lonSpan <= 0 {
			return
		}
		if int64(latSpan)*int64(lonSpan) > int64(len(ix.cells)) {
			for k, segs := range ix.cells {
				if k[0] >= minLatC && k[0] <= maxLatC && k[1] >= minLonC && k[1] <= maxLonC {
					out = append(out, segs...)
				}
			}
			return
		}
		for lc := minLatC; lc <= maxLatC; lc++ {
			for nc := minLonC; nc <= maxLonC; nc++ {
				if segs, ok := ix.cells[[2]int{lc, nc}]; ok {
					out = append(out, segs...)
				}
			}
		}
	}

	if math.Abs(bLon-aLon) > 180 {
		loLon := math.Min(aLon, bLon)
		hiLon := math.Max(aLon, bLon)
		queryBox(segIndexCell(-180), segIndexCell(loLon))
		queryBox(segIndexCell(hiLon), segIndexCell(180))
	} else {
		queryBox(segIndexCell(math.Min(aLon, bLon)), segIndexCell(math.Max(aLon, bLon)))
	}

	if len(out) <= 1 {
		return out
	}
	sort.Ints(out)
	return slices.Compact(out)
}

// segmentCrossing tests whether segment AB intersects segment CD in unwrapped
// (dLon, dLat) coordinates relative to aLon, returning the intersection
// coordinate (lat, lon) on CD and the segment parameters t in [0, 1] along AB
// and u in [0, 1] along CD. Parallel and collinear pairs return ok == false.
//
// Every product meeting + or - carries an explicit float64(...) conversion so
// FMA-capable architectures produce the same bits as non-FMA ones.
func segmentCrossing(aLat, aLon, bLat, bLon, cLat, cLon, dLat, dLon float64) (lat, lon, t, u float64, ok bool) {
	ax, ay := 0.0, aLat
	bx, by := wrapLonDelta(bLon-aLon), bLat
	cx, cy := wrapLonDelta(cLon-aLon), cLat
	dx, dy := cx+wrapLonDelta(dLon-cLon), dLat

	if math.Max(ax, bx) < math.Min(cx, dx) || math.Max(cx, dx) < math.Min(ax, bx) ||
		math.Max(ay, by) < math.Min(cy, dy) || math.Max(cy, dy) < math.Min(ay, by) {
		return 0, 0, 0, 0, false
	}

	rx, ry := bx-ax, by-ay
	sx, sy := dx-cx, dy-cy
	den := float64(rx*sy) - float64(ry*sx)
	if den == 0 {
		return 0, 0, 0, 0, false
	}

	qpx, qpy := cx-ax, cy-ay
	t = (float64(qpx*sy) - float64(qpy*sx)) / den
	u = (float64(qpx*ry) - float64(qpy*rx)) / den
	if !(t >= 0 && t <= 1 && u >= 0 && u <= 1) {
		return 0, 0, 0, 0, false
	}

	switch u {
	case 0:
		lat, lon = cLat, cLon
	case 1:
		lat, lon = dLat, dLon
	default:
		lat = cLat + float64(u*(dLat-cLat))
		lon = wrapLon(cLon + float64(u*wrapLonDelta(dLon-cLon)))
	}
	if math.IsNaN(lat) || math.IsNaN(lon) {
		return 0, 0, 0, 0, false
	}
	return lat, lon, t, u, true
}

// arcCumDistM returns the cumulative HaversineMetres along verts, matching
// SplitPolylineAtFraction and WalkProjector.
func arcCumDistM(verts []Point) []float64 {
	cum := make([]float64, len(verts))
	for i := 1; i < len(verts); i++ {
		cum[i] = cum[i-1] + HaversineMetres(
			verts[i-1].Lat, verts[i-1].Lon,
			verts[i].Lat, verts[i].Lon,
		)
	}
	return cum
}

// pointOnAnyOnPiece reports whether (lat, lon) lies within
// onCanonCollisionDistM of any ON segment of pts.
func pointOnAnyOnPiece(pts []Point, onRanges []OnPieceRange, lat, lon float64) bool {
	if len(onRanges) == 0 || len(pts) < 2 {
		return false
	}
	for i := 0; i+1 < len(pts); i++ {
		if !segmentIsOnCanon(onRanges, i) {
			continue
		}
		if pointToSegmentDistM(pts[i], pts[i+1], lat, lon) <= onCanonCollisionDistM {
			return true
		}
	}
	return false
}

// pointToSegmentDistM returns the great-circle distance in metres from
// (lat, lon) to the closest point on segment a -> b, solved in the same
// probe-centred equirectangular frame used by WalkProjector.
func pointToSegmentDistM(a, b Point, lat, lon float64) float64 {
	const metresPerDeg = math.Pi * 6371000.0 / 180.0
	cosLat := detmath.Cos(lat * math.Pi / 180.0)

	aDLon := wrapLonDelta(a.Lon - lon)
	segDLon := wrapLonDelta(b.Lon - a.Lon)
	bDLon := aDLon + segDLon
	ax, ay := float64(aDLon*metresPerDeg*cosLat), float64((a.Lat-lat)*metresPerDeg)
	bx, by := float64(bDLon*metresPerDeg*cosLat), float64((b.Lat-lat)*metresPerDeg)

	dx, dy := bx-ax, by-ay
	lenSq := float64(dx*dx) + float64(dy*dy)
	t := 0.0
	if lenSq > 0 {
		t = -(float64(ax*dx) + float64(ay*dy)) / lenSq
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}

	var pLat, pLon float64
	switch t {
	case 0:
		pLat, pLon = a.Lat, a.Lon
	case 1:
		pLat, pLon = b.Lat, b.Lon
	default:
		pLat = a.Lat + float64(t*(b.Lat-a.Lat))
		pLon = wrapLon(a.Lon + float64(t*segDLon))
	}
	return HaversineMetres(lat, lon, pLat, pLon)
}
