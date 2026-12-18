package merge

import (
	"context"
	"fmt"
	"math"
	"sort"
)

const crossingMeasureDedupeEps = 1e-6

type crossingHit struct {
	segIdx   int
	u        float64
	measureM float64
	lat      float64
	lon      float64
}

// splitCanonAtCrossings detects mid-arc crossings between the OFF stretches of
// an incoming leg and un-ridden canon arcs, splitting each crossed canon arc
// in descending measure order so a node exists at the crossing before the
// symmetric snap runs.
//
// It modifies canon only: the incoming leg picks up the minted crossing nodes
// immediately afterwards via legSeamsFromNearbyNodes, which uses the returned
// mintedNodes set to mark those seams as newly minted rather than pre-existing
// adoptions.
func splitCanonAtCrossings(
	ctx context.Context,
	canon Canon,
	pts []Point,
	onRanges []OnPieceRange,
	rides *LegRides,
) (CrossingReport, map[NodeID]bool, error) {
	if len(pts) < 2 {
		return CrossingReport{}, nil, nil
	}

	ix, offPts := newOffSegIndex(pts, onRanges)
	if len(offPts) == 0 {
		return CrossingReport{}, nil, nil
	}

	ridden := make(map[ArcID]bool)
	if rides != nil {
		for _, r := range rides.ByPiece {
			if r == nil {
				continue
			}
			for _, aid := range r.Arcs {
				ridden[aid] = true
			}
		}
	}

	minLat, maxLat, minLon, maxLon := walkSearchBox(offPts, EndpointWarpRadiusM)
	// An antimeridian-crossing canon arc has vertices on both sides of ±180°,
	// so its stored AABB spans [negLon, posLon] and can miss a narrow query box
	// tucked inside (posLon, 180] or [-180, negLon). Widen longitude when the
	// OFF walk approaches the ±180° seam.
	if minLon < -170 || maxLon > 170 {
		minLon, maxLon = -180, 180
	}
	cands, err := canon.ArcsInRect(ctx, Bounds{
		MinLat: minLat,
		MaxLat: maxLat,
		MinLon: minLon,
		MaxLon: maxLon,
	})
	if err != nil {
		return CrossingReport{}, nil, fmt.Errorf("crossing splits: query canon arcs: %w", err)
	}

	var rep CrossingReport
	var mintedNodes map[NodeID]bool

	for _, c := range cands {
		if ridden[c.ID] || len(c.Vertices) < 2 {
			continue
		}
		cum := arcCumDistM(c.Vertices)
		totalM := cum[len(cum)-1]
		if !(totalM > 0) {
			continue
		}

		var hits []crossingHit
		for j := 0; j+1 < len(c.Vertices); j++ {
			c0, c1 := c.Vertices[j], c.Vertices[j+1]
			nearOff := ix.near(c0.Lat, c0.Lon, c1.Lat, c1.Lon)
			for _, i := range nearOff {
				lat, lon, t, u, ok := segmentCrossing(
					pts[i].Lat, pts[i].Lon, pts[i+1].Lat, pts[i+1].Lon,
					c0.Lat, c0.Lon, c1.Lat, c1.Lon,
				)
				if !ok {
					continue
				}
				// Skip exact leg-terminal touches: the T-junction pass owns leg terminals.
				if (i == 0 && t == 0) || (i == len(pts)-2 && t == 1) {
					continue
				}
				var measureM float64
				switch u {
				case 0:
					measureM = cum[j]
				case 1:
					measureM = cum[j+1]
				default:
					measureM = cum[j] + float64(u*(cum[j+1]-cum[j]))
				}
				hits = append(hits, crossingHit{
					segIdx:   j,
					u:        u,
					measureM: measureM,
					lat:      lat,
					lon:      lon,
				})
			}
		}
		if len(hits) == 0 {
			continue
		}

		sort.Slice(hits, func(a, b int) bool {
			if hits[a].measureM != hits[b].measureM {
				return hits[a].measureM > hits[b].measureM
			}
			if hits[a].segIdx != hits[b].segIdx {
				return hits[a].segIdx > hits[b].segIdx
			}
			if hits[a].lat != hits[b].lat {
				return hits[a].lat < hits[b].lat
			}
			return hits[a].lon < hits[b].lon
		})

		deduped := hits[:0]
		for _, h := range hits {
			if len(deduped) > 0 && math.Abs(deduped[len(deduped)-1].measureM-h.measureM) <= crossingMeasureDedupeEps {
				continue
			}
			deduped = append(deduped, h)
		}

		liveID := c.ID
		liveVerts := c.Vertices
		liveTotalM := totalM
		splitSegIdx := -1
		splitU := 0.0

		for k, xp := range deduped {
			// Earlier splits in this loop are strictly at higher measure, so all
			// segments before splitSegIdx are unchanged in liveVerts and keep
			// their original measure. Only when a subsequent hit lands on the
			// same truncated segment as the previous split do we rescale its
			// linear parameter u onto [0, splitU] of the shortened tail segment,
			// matching SplitPolylineAtFraction without globally re-projecting
			// (which can jump to another pass on a looping or out-and-back arc).
			measureM := xp.measureM
			if xp.segIdx == splitSegIdx {
				liveSegLen := liveTotalM - cum[xp.segIdx]
				switch {
				case xp.u == 0:
					measureM = cum[xp.segIdx]
				case splitU > 0 && xp.u < splitU && liveSegLen > 0:
					uLive := xp.u / splitU
					measureM = cum[xp.segIdx] + float64(uLive*liveSegLen)
				default:
					measureM = liveTotalM
				}
			}
			frac := 0.0
			if liveTotalM > 0 {
				frac = measureM / liveTotalM
			}

			// 1. On-arc endpoint identity rule: adopt an endpoint node of the
			// live arc when the crossing lands within EndpointWarpRadiusM.
			d := math.Min(
				HaversineMetres(xp.lat, xp.lon, liveVerts[0].Lat, liveVerts[0].Lon),
				HaversineMetres(xp.lat, xp.lon, liveVerts[len(liveVerts)-1].Lat, liveVerts[len(liveVerts)-1].Lon),
			)
			if d <= EndpointWarpRadiusM {
				rep.Canon = append(rep.Canon, CrossingRecord{
					Lat:          xp.lat,
					Lon:          xp.lon,
					ArcID:        liveID,
					Fraction:     frac,
					Outcome:      CrossingAdoptedArcEndNode,
					AdoptedDistM: d,
				})
				continue
			}

			// 2. Terminal-fraction / measureEps guard.
			if !(liveTotalM > 0) || measureM <= measureEps || measureM >= liveTotalM-measureEps || !(frac > 0 && frac < 1) {
				rep.Canon = append(rep.Canon, CrossingRecord{
					Lat:      xp.lat,
					Lon:      xp.lon,
					ArcID:    liveID,
					Fraction: frac,
					Outcome:  CrossingDeclineTerminalFraction,
				})
				continue
			}

			// 3. ON+OFF collision guard: never split a canon arc at a point
			// that also lies on one of this leg's ON pieces.
			if pointOnAnyOnPiece(pts, onRanges, xp.lat, xp.lon) {
				rep.Canon = append(rep.Canon, CrossingRecord{
					Lat:      xp.lat,
					Lon:      xp.lon,
					ArcID:    liveID,
					Fraction: frac,
					Outcome:  CrossingDeclineOnCanon,
				})
				continue
			}

			// 4. Preview split coordinate and check ON+OFF collision and
			// network-wide one-node rule against both the geometric crossing
			// and the exact coordinate SplitArc would mint.
			arc, err := canon.Arc(ctx, liveID)
			if err != nil {
				return CrossingReport{}, nil, fmt.Errorf("crossing splits: read arc %d: %w", liveID, err)
			}
			start, _, err := canon.Node(ctx, arc.StartNodeID)
			if err != nil {
				return CrossingReport{}, nil, fmt.Errorf("crossing splits: read start node %d of arc %d: %w", arc.StartNodeID, liveID, err)
			}
			end, _, err := canon.Node(ctx, arc.EndNodeID)
			if err != nil {
				return CrossingReport{}, nil, fmt.Errorf("crossing splits: read end node %d of arc %d: %w", arc.EndNodeID, liveID, err)
			}
			sp := SplitPolylineAtFraction(start, end, arc.Polyline, frac)
			if pointOnAnyOnPiece(pts, onRanges, sp.Lat, sp.Lon) {
				rep.Canon = append(rep.Canon, CrossingRecord{
					Lat:      xp.lat,
					Lon:      xp.lon,
					ArcID:    liveID,
					Fraction: frac,
					Outcome:  CrossingDeclineOnCanon,
				})
				continue
			}

			if nb, found, err := nearestNode(ctx, canon, xp.lat, xp.lon, EndpointWarpRadiusM, nil); err != nil {
				return CrossingReport{}, nil, fmt.Errorf("crossing splits: nearest node at crossing: %w", err)
			} else if found {
				rep.Canon = append(rep.Canon, CrossingRecord{
					Lat:      xp.lat,
					Lon:      xp.lon,
					ArcID:    liveID,
					Fraction: frac,
					Outcome:  CrossingDeclineNodeInRadius,
					NodeID:   nb.ID,
				})
				continue
			}
			if nb, found, err := nearestNode(ctx, canon, sp.Lat, sp.Lon, EndpointWarpRadiusM, nil); err != nil {
				return CrossingReport{}, nil, fmt.Errorf("crossing splits: nearest node at split coordinate: %w", err)
			} else if found {
				rep.Canon = append(rep.Canon, CrossingRecord{
					Lat:      xp.lat,
					Lon:      xp.lon,
					ArcID:    liveID,
					Fraction: frac,
					Outcome:  CrossingDeclineNodeInRadius,
					NodeID:   nb.ID,
				})
				continue
			}

			// 5. Commit split.
			ids, err := canon.SplitArc(ctx, liveID, sp)
			if err != nil {
				return CrossingReport{}, nil, fmt.Errorf("crossing splits: split arc %d: %w", liveID, err)
			}
			if ids.Node <= 0 {
				return CrossingReport{}, nil, fmt.Errorf("canon returned node id %d for the node a split of arc %d minted: node ids start at 1", int64(ids.Node), liveID)
			}
			rep.Canon = append(rep.Canon, CrossingRecord{
				Lat:                  sp.Lat,
				Lon:                  sp.Lon,
				ArcID:                liveID,
				Fraction:             frac,
				Outcome:              CrossingMinted,
				NodeID:               ids.Node,
				PriorHalfID:          ids.Prior,
				NextHalfID:           ids.Next,
				ConsumedParentVertex: sp.ConsumedParentVertex,
			})
			if mintedNodes == nil {
				mintedNodes = make(map[NodeID]bool)
			}
			mintedNodes[ids.Node] = true

			if k+1 < len(deduped) {
				liveID = ids.Prior
				liveArc, ok, err := canon.CanonArc(ctx, liveID)
				if err != nil {
					return CrossingReport{}, nil, fmt.Errorf("crossing splits: read prior half %d: %w", liveID, err)
				}
				if !ok {
					return CrossingReport{}, nil, fmt.Errorf("crossing splits: prior half %d missing after split", liveID)
				}
				liveVerts = liveArc.Vertices
				liveCum := arcCumDistM(liveVerts)
				liveTotalM = liveCum[len(liveCum)-1]
				splitSegIdx = xp.segIdx
				splitU = xp.u
			}
		}
	}

	return rep, mintedNodes, nil
}
