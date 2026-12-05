package geojson

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/dave/vnx/go/pkg/vnx"
)

// The JSON emission. It is hand-streamed rather than built as a tree and
// handed to json.Marshal, for the reason spec §4.1b gives: a whole-library
// track is large, and materialising it costs 6× the peak heap and 22% more
// time than streaming it. Everything here writes straight through the sticky
// writer and checks nothing; [Write] makes the one check at the end.
//
// ⚠ THE LAYOUT IS ONE FEATURE PER LINE, and that is for the golden. §6.1
// compares bytes, and a single-line FeatureCollection turns a one-feature
// change into a diff of the whole file that no reviewer can read. The features
// themselves stay compact: an indented position list would multiply a 2M-pip
// export by the width of the indent for nobody's benefit.

// begin opens a Feature and writes its properties. The caller writes the
// geometry next and then calls end.
func (f *features) begin(name, description string) {
	if f.emitted == 0 {
		f.sw.WriteString("\n")
	} else {
		f.sw.WriteString(",\n")
	}
	f.emitted++
	f.sw.WriteString(`{"type":"Feature","properties":{`)
	// ⚠ name AND description ONLY (§2.3). Tags, style and hidden state are
	// NOT here and must not be added: `properties` is schemaless, which is
	// exactly what makes an <extensions> block easy to rationalise into it.
	//
	// An EMPTY name is omitted rather than written as "". The item has no
	// name; `"name": ""` asserts it has one that is blank, and a consumer
	// showing an empty label is worse off than one showing none.
	sep := ""
	if name != "" {
		f.sw.WriteString(`"name":`)
		f.str(name)
		sep = ","
	}
	if description != "" {
		f.sw.WriteString(sep + `"description":`)
		f.str(description)
	}
	f.sw.WriteString(`},"geometry":`)
}

// end closes the Feature the last begin opened.
func (f *features) end() { f.sw.WriteString("}") }

func (f *features) str(s string) {
	// json.Marshal is the escaper. Hand-rolling one is how a lone U+2028 or a
	// control character becomes an unparseable file.
	b, err := json.Marshal(s)
	if err != nil {
		// A Go string is always marshalable; this cannot happen, and a silent
		// fallback to the raw bytes would emit invalid JSON if it ever did.
		f.sw.WriteString(`""`)
		return
	}
	f.sw.WriteBytes(b)
}

// number renders with ECMAScript semantics, including the negative-zero rule:
// JSON.stringify(-0) is "0", and a sign that carries no information is not worth
// two writers disagreeing about.
//
// ⚠ A NON-FINITE COORDINATE CANNOT REACH HERE FROM Decode — decodePosition
// refuses NaN and ±Inf — but a hand-built Document can carry one, and
// json.Marshal fails on it. Rendering it as null would put a null ordinate in
// a position array, which RFC 7946 forbids outright; 0 would put the point off
// Africa. Neither is a thing to do quietly, so the write is failed.
func (f *features) number(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		f.fail(fmt.Errorf("geojson: coordinate %v is not finite", v))
		return
	}
	if v == 0 {
		v = 0 // -0 renders as 0
	}
	b, err := json.Marshal(v)
	if err != nil {
		f.fail(err)
		return
	}
	f.sw.WriteBytes(b)
}

// position writes one coordinate array.
//
// ⚠ THIS IS WHERE GeoJSON ROUNDS, and it is the only place — every Point,
// LineString, MultiLineString and Polygon ordinate goes through here. It sits
// AFTER the geometry: ringFor has already checked closure and fixed the
// winding, and appendJoined has already dropped the duplicate arc endpoint, all
// against full values. See vnx/round.go.
func (f *features) position(p vnx.Position) {
	p = vnx.RoundPosition(p)
	f.sw.WriteString("[")
	f.number(p.Lon)
	f.sw.WriteString(",")
	f.number(p.Lat)
	// ⚠ TWO ELEMENTS WHEN ELEVATION IS UNKNOWN (RFC 7946 §3.1.1). NEVER a
	// null third ordinate — the RFC does not allow one — and never 0, which
	// would silently put every unknown point at sea level. Time is not a
	// position channel in GeoJSON at all and is dropped; that is a matrix
	// fact, not a per-item casualty.
	if p.Ele != nil {
		f.sw.WriteString(",")
		f.number(*p.Ele)
	}
	f.sw.WriteString("]")
}

func (f *features) positions(ps []vnx.Position) {
	f.sw.WriteString("[")
	for i := range ps {
		if i > 0 {
			f.sw.WriteString(",")
		}
		f.position(ps[i])
	}
	f.sw.WriteString("]")
}

func (f *features) point(p vnx.Position) {
	f.sw.WriteString(`{"type":"Point","coordinates":`)
	f.position(p)
	f.sw.WriteString("}")
}

func (f *features) lineString(ps []vnx.Position) {
	parts := splitAntimeridianLine(ps)
	if len(parts) > 1 {
		f.writeMultiLineString(parts)
		return
	}
	f.sw.WriteString(`{"type":"LineString","coordinates":`)
	f.positions(parts[0])
	f.sw.WriteString("}")
}

func (f *features) multiLineString(lines [][]vnx.Position) {
	var split [][]vnx.Position
	for _, l := range lines {
		split = append(split, splitAntimeridianLine(l)...)
	}
	f.writeMultiLineString(split)
}

func (f *features) writeMultiLineString(lines [][]vnx.Position) {
	f.sw.WriteString(`{"type":"MultiLineString","coordinates":[`)
	for i, l := range lines {
		if i > 0 {
			f.sw.WriteString(",")
		}
		f.positions(l)
	}
	f.sw.WriteString("]}")
}

// polygon writes the ONE closed ring a [vnx.Area] is, or splits it across ±180°
// into a MultiPolygon per RFC 7946 §3.1.9 when an edge crosses the antimeridian.
func (f *features) polygon(ring []vnx.Position) {
	rings := splitAntimeridianPolygon(ring)
	if len(rings) > 1 {
		f.sw.WriteString(`{"type":"MultiPolygon","coordinates":[`)
		for i, r := range rings {
			if i > 0 {
				f.sw.WriteString(",")
			}
			f.sw.WriteString("[")
			f.positions(r)
			f.sw.WriteString("]")
		}
		f.sw.WriteString("]}")
		return
	}
	f.sw.WriteString(`{"type":"Polygon","coordinates":[`)
	f.positions(rings[0])
	f.sw.WriteString("]}")
}

func lerpEle(a, b *float64, t float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	v := *a + t*(*b-*a)
	return &v
}

func cloneEle(e *float64) *float64 {
	if e == nil {
		return nil
	}
	v := *e
	return &v
}

// splitAntimeridianLine splits a polyline at ±180° per RFC 7946 §3.1.9
// whenever a segment crosses the antimeridian (|b.Lon - a.Lon| > 180).
func splitAntimeridianLine(ps []vnx.Position) [][]vnx.Position {
	crosses := false
	for i := 0; i+1 < len(ps); i++ {
		if math.Abs(ps[i+1].Lon-ps[i].Lon) > 180 {
			crosses = true
			break
		}
	}
	if !crosses {
		return [][]vnx.Position{ps}
	}
	var parts [][]vnx.Position
	cur := []vnx.Position{ps[0]}
	for i := 0; i+1 < len(ps); i++ {
		a, b := ps[i], ps[i+1]
		diff := b.Lon - a.Lon
		if math.Abs(diff) <= 180 {
			cur = append(cur, b)
			continue
		}
		var exitLon, enterLon, dLon, t float64
		if diff < -180 {
			dLon = (b.Lon + 360) - a.Lon
			if dLon != 0 {
				t = (180 - a.Lon) / dLon
			}
			exitLon, enterLon = 180, -180
		} else {
			dLon = (a.Lon + 360) - b.Lon
			if dLon != 0 {
				t = (a.Lon + 180) / dLon
			}
			exitLon, enterLon = -180, 180
		}
		crossLat := a.Lat + t*(b.Lat-a.Lat)
		crossEle := lerpEle(a.Ele, b.Ele, t)
		exitPt := vnx.Position{Lon: exitLon, Lat: crossLat, Ele: crossEle}
		enterPt := vnx.Position{Lon: enterLon, Lat: crossLat, Ele: cloneEle(crossEle)}
		if a.Lon != exitLon || a.Lat != crossLat {
			cur = append(cur, exitPt)
		}
		if len(cur) >= 2 {
			parts = append(parts, cur)
		}
		if b.Lon == enterLon && b.Lat == crossLat {
			cur = []vnx.Position{b}
		} else {
			cur = []vnx.Position{enterPt, b}
		}
	}
	if len(cur) >= 2 {
		parts = append(parts, cur)
	}
	if len(parts) == 0 {
		return [][]vnx.Position{ps}
	}
	return parts
}

// splitAntimeridianPolygon splits a closed exterior ring at ±180° per
// RFC 7946 §3.1.9 using half-plane clipping on the unwrapped ring.
func splitAntimeridianPolygon(ring []vnx.Position) [][]vnx.Position {
	crosses := false
	for i := 0; i+1 < len(ring); i++ {
		if math.Abs(ring[i+1].Lon-ring[i].Lon) > 180 {
			crosses = true
			break
		}
	}
	if !crosses || len(ring) < 4 {
		return [][]vnx.Position{ring}
	}
	open := ring[:len(ring)-1]
	unwrapped := make([]vnx.Position, len(open))
	shift := 0.0
	unwrapped[0] = open[0]
	minLon, maxLon := open[0].Lon, open[0].Lon
	for i := 1; i < len(open); i++ {
		dLon := open[i].Lon - open[i-1].Lon
		if dLon > 180 {
			shift -= 360
		} else if dLon < -180 {
			shift += 360
		}
		p := open[i]
		p.Lon += shift
		unwrapped[i] = p
		if p.Lon < minLon {
			minLon = p.Lon
		}
		if p.Lon > maxLon {
			maxLon = p.Lon
		}
	}
	// Shift unwrapped longitudes by multiples of 360° so the cut sits at +180°.
	adjust := 0.0
	for maxLon+adjust <= 180 {
		adjust += 360
	}
	for minLon+adjust >= 180 {
		adjust -= 360
	}
	if adjust != 0 {
		for i := range unwrapped {
			unwrapped[i].Lon += adjust
		}
	}

	var out [][]vnx.Position
	if west := clipRingHalfPlane(unwrapped, 180, true, 0); len(west) >= 4 {
		out = append(out, west)
	}
	if east := clipRingHalfPlane(unwrapped, 180, false, -360); len(east) >= 4 {
		out = append(out, east)
	}
	if len(out) == 0 {
		return [][]vnx.Position{ring}
	}
	return out
}

// clipRingHalfPlane clips an open polygon ring against Lon <= cut (keepLE true)
// or Lon >= cut (keepLE false), shifts output longitudes by lonShift, and
// returns a closed ring (or nil if fewer than 3 distinct vertices survive).
func clipRingHalfPlane(open []vnx.Position, cut float64, keepLE bool, lonShift float64) []vnx.Position {
	inside := func(p vnx.Position) bool {
		if keepLE {
			return p.Lon <= cut
		}
		return p.Lon >= cut
	}
	intersect := func(a, b vnx.Position) vnx.Position {
		t := (cut - a.Lon) / (b.Lon - a.Lon)
		return vnx.Position{
			Lon: cut,
			Lat: a.Lat + t*(b.Lat-a.Lat),
			Ele: lerpEle(a.Ele, b.Ele, t),
		}
	}
	var clipped []vnx.Position
	n := len(open)
	for i := 0; i < n; i++ {
		a := open[i]
		b := open[(i+1)%n]
		aIn, bIn := inside(a), inside(b)
		if aIn && bIn {
			clipped = append(clipped, b)
		} else if aIn && !bIn {
			clipped = append(clipped, intersect(a, b))
		} else if !aIn && bIn {
			clipped = append(clipped, intersect(a, b), b)
		}
	}
	if len(clipped) < 3 {
		return nil
	}
	// Apply lonShift and drop consecutive duplicate positions.
	dedup := make([]vnx.Position, 0, len(clipped)+1)
	for _, p := range clipped {
		p.Lon += lonShift
		if len(dedup) > 0 && dedup[len(dedup)-1].Lon == p.Lon && dedup[len(dedup)-1].Lat == p.Lat {
			continue
		}
		dedup = append(dedup, p)
	}
	if len(dedup) > 1 && dedup[0].Lon == dedup[len(dedup)-1].Lon && dedup[0].Lat == dedup[len(dedup)-1].Lat {
		dedup = dedup[:len(dedup)-1]
	}
	if len(dedup) < 3 {
		return nil
	}
	return append(dedup, dedup[0])
}
