package vnx

import (
	"fmt"
	"strconv"
)

// The substrate the lossy writers share (spec 5b §2.2, §2.7, §4.1b).
//
// GPX, KML and GeoJSON live in SUBPACKAGES of this one — pkg/vnx/gpx, /kml,
// /geojson — and are written by three agents in parallel. Everything in this
// file exists because all three need it and none may answer it alone: three
// answers to one question in one format family is drift with a build behind
// it.
//
// ⚠ THE CONVENTIONS EVERY WRITER DIAGNOSTIC FOLLOWS, pinned here so the three
// cannot disagree:
//
//  1. **Code is always set.** A writer diagnostic reaches a USER, and the
//     bridge can only translate it through the Code. An empty Code is refused
//     at the boundary (vnxbridge.writerDiagnostic), not defaulted.
//  2. **Path is always set**, to the document pointer of the thing that was
//     dropped — "/areas/3", "/networks/1", "/folders/2", "/app.viatrail.rulesets" — the
//     same JSON-pointer convention the decode sites use. It is what lets an
//     agent reading `vnx convert`'s stderr go straight to the offending
//     element instead of hunting by name.
//  3. **Args[0] is the item's own Name, verbatim and unprefixed**, wherever
//     the item has one. An item inside a network passes its label from
//     [LabelNetwork] instead, and that label is never empty: the item's own
//     name (a highlight's is optional, §3.3.3), or else an integer unique
//     within the network. NOT the flattened folder path: KML keeps real
//     folders and would never build one, so a path here would make the same
//     diagnostic read differently per format for no gain. An unnamed item
//     outside a network passes its empty name rather than a substitute —
//     inventing "(untitled)" in this package would be untranslatable English
//     on a French screen. An application key's name is its key, so
//     [AppKeyDiagnostics] passes the key.
//  4. **Severity is Warning at every writer site.** Every one of them reports
//     something DROPPED, which is exactly what Warning is documented to mean.
//  5. **One diagnostic per dropped ITEM, never per dropped attribute.** A
//     GeoJSON export carries the name only (§2.3), so data
//     records and hidden state are lost on every item in the library — one
//     diagnostic each would bury the real casualties under hundreds of rows
//     nobody can act on. Attribute-level losses are matrix facts, proven by
//     the per-cell tests of §6.3, not per-item diagnostics. An application
//     key counts as an item here: each dropped key raises one diagnostic,
//     however much its value holds ([AppKeyDiagnostics]).
//  6. **Diagnostics come out in document order**, because the walk is in
//     document order and a stable order is what makes them comparable
//     between runs.

// WriteReport is what one writer produced. Every writer returns it:
//
//	func Write(w io.Writer, d *vnx.Document) (vnx.WriteReport, error)
//
// ⚠ Emitted IS WHY THIS IS A STRUCT AND NOT JUST []Diagnostic, and it closes a
// real hole (spec 5b §2.2, T3). vnxbridge refuses an EMPTY export — but its
// check runs inside Export, before any format is known, and asks whether the
// DOCUMENT is empty. Select two networks and choose GPX: the document holds
// two networks and is not empty, Export succeeds, the writer then drops both
// (§2.6) and streams a header-only file, and the sink syncs and renames it
// into place as a success. That is the file §2.2 calls "worse than an error,
// because it looks like a success".
//
// The count is reported by the WRITER because the writer is the only thing
// that knows what its format kept. Re-deriving "what would GPX keep" in
// vnxbridge would be a second answer to that question, drifting from the first
// the day either changes — the duplicated truth §2.4 exists to prevent.
type WriteReport struct {
	// Emitted is how many top-level OBJECTS the writer wrote: <wpt>, <rte> and <trk>
	// in GPX, <Placemark> in KML, Feature in GeoJSON.
	//
	// ⚠ A CONTAINER IS NOT AN OBJECT. KML's <Folder> nests real folders and
	// carries no geometry, so it does not count; a KML export of nothing but
	// empty folders is a file holding nothing and is refused, exactly as the
	// GPX-of-networks case is. Count the things that put something on a map.
	Emitted int
	// Diagnostics is one entry per casualty, in document order, each
	// following the six conventions above.
	Diagnostics []Diagnostic
}

// PathSeparator joins the segments of a flattened name (spec §2.7, Dave
// 2026-09-02). Space, slash, space — the spaces are part of the ruling.
const PathSeparator = " / "

const (
	memoUnresolved uint8 = iota
	memoVisiting
	memoResolved
)

type folderMemo struct {
	path  string
	ok    bool
	state uint8
}

// FolderIndex resolves folder paths and flattened item names for one
// [Document], building the id-to-index map once and memoizing each folder's
// resolved path on first use.
//
// Build one per document write via [NewFolderIndex] rather than calling
// [FolderPath] or [FlatName] per item, which would rebuild the folder map on
// every lookup. A FolderIndex is not safe for concurrent use by multiple
// goroutines.
type FolderIndex struct {
	folders []Folder
	index   map[string]int
	memo    []folderMemo
}

// NewFolderIndex builds a [FolderIndex] for d. Duplicate folder ids use
// last-wins semantics, matching [FolderPath].
func NewFolderIndex(d *Document) *FolderIndex {
	if d == nil || len(d.Folders) == 0 {
		return &FolderIndex{}
	}
	index := make(map[string]int, len(d.Folders))
	for i := range d.Folders {
		index[d.Folders[i].ID] = i
	}
	return &FolderIndex{
		folders: d.Folders,
		index:   index,
		memo:    make([]folderMemo, len(d.Folders)),
	}
}

// Path returns the flattened path of the folder with this id, with the same
// semantics as [FolderPath], memoizing resolved folders on first use.
func (fi *FolderIndex) Path(folderID string) (string, bool) {
	if folderID == "" {
		return "", true
	}
	if fi == nil || len(fi.index) == 0 {
		return "", false
	}
	start, ok := fi.index[folderID]
	if !ok {
		return "", false
	}
	if m := &fi.memo[start]; m.state == memoResolved {
		return m.path, m.ok
	}
	return fi.resolve(start)
}

func (fi *FolderIndex) resolve(start int) (string, bool) {
	var chain []int
	cur := start
	var basePath string
	baseOK := false
	hasBase := false

	for {
		m := &fi.memo[cur]
		if m.state == memoResolved {
			basePath = m.path
			baseOK = m.ok
			hasBase = true
			break
		}
		if m.state == memoVisiting {
			// A cycle: no folder on this chain has a path.
			baseOK = false
			break
		}
		m.state = memoVisiting
		chain = append(chain, cur)

		parent := fi.folders[cur].Parent
		if parent == "" {
			baseOK = true
			break
		}
		next, ok := fi.index[parent]
		if !ok {
			// A parent naming nothing leaves the rest of the path unknowable.
			// Returning the part we walked would be a plausible half-path
			// nothing marks as partial.
			baseOK = false
			break
		}
		cur = next
	}

	if !baseOK {
		for _, idx := range chain {
			fi.memo[idx] = folderMemo{state: memoResolved}
		}
		return "", false
	}

	// Unwind chain from highest ancestor down to start so every visited
	// folder is memoized on this walk.
	path := basePath
	for k := len(chain) - 1; k >= 0; k-- {
		idx := chain[k]
		if hasBase {
			path = path + PathSeparator + fi.folders[idx].Name
		} else {
			path = fi.folders[idx].Name
			hasBase = true
		}
		fi.memo[idx] = folderMemo{
			path:  path,
			ok:    true,
			state: memoResolved,
		}
	}
	return path, true
}

// FlatName returns the flattened name of an item in folderID, with the same
// semantics as [FlatName].
func (fi *FolderIndex) FlatName(folderID, name string) (string, bool) {
	path, ok := fi.Path(folderID)
	if !ok || path == "" {
		return name, ok
	}
	return path + PathSeparator + name, true
}

// FolderPath is the flattened path of the folder with this id: "Foo / Bar",
// root first, joined by [PathSeparator].
//
// It returns ("", true) for the root — folderID "" — because an item at the
// root keeps its BARE NAME WITH NO PREFIX (§2.7). That is a found path, not a
// failure, and the two must not be confused: a caller treating "" as an error
// would diagnose every root item in the library.
//
// ok is false when no path could be built: the id names no folder in this
// document, or its parent chain forms a cycle. The caller keeps the item and
// uses its bare name, and raises [CodeFolderPathUnavailable] — losing a
// position in a tree the format cannot express anyway is not worth dropping an
// item over, and it is not worth hiding either.
//
// ⚠ THE WALK IS BOUNDED BY THE FOLDER COUNT, so a cyclic document cannot hang
// a writer. The trigger is narrow, and overstating it in a comment would be
// its own kind of wrong: [resolveParents] clears both dangling and circular
// parents at DECODE, so a Document read from a file never reaches here with a
// cycle. A hand-built Document can — pkg/vnx is a public package and a
// Document is an ordinary Go struct anyone may fill in — and "a writer must
// not hang on any input" is not a claim that wants an exception.
//
// ⚠ AN ANCESTOR WITH AN EMPTY NAME CONTRIBUTES AN EMPTY SEGMENT rather than
// being skipped. Skipping it would quietly flatten two levels into one, which
// is a fallback hiding a malformed document; " / Bar" is odd-looking and
// truthful.
func FolderPath(d *Document, folderID string) (string, bool) {
	if folderID == "" {
		return "", true
	}
	return NewFolderIndex(d).Path(folderID)
}

// FlatName is the name an item carries in a format with no folders (§2.7):
// its folder path, then its own name, joined by [PathSeparator].
//
// ⚠ IT EXISTS SO GPX AND GEOJSON CANNOT DISAGREE ABOUT THE JOIN. The
// separator's spaces, the root having no prefix, and what happens when the
// path is unavailable are three details two independent writers would answer
// two ways, and the difference would show up as one format's names silently
// differing from the other's.
//
// KML does not call this: it has real nested <Folder> elements and keeps the
// tree.
func FlatName(d *Document, folderID, name string) (string, bool) {
	if folderID == "" {
		return name, true
	}
	return NewFolderIndex(d).FlatName(folderID, name)
}

// AppKeyDiagnostics is one [CodeAppKeyUnsupported] diagnostic per application
// key in the document, in the order [Document.AppKeys] holds them. Every lossy
// writer drops every application key, and calls this rather than building its
// own, so the three cannot disagree about the path, the args or the count.
//
// Path is the key as a JSON Pointer ([RFC 6901]) — "/app.viatrail.rulesets" —
// and Args[0] is the key verbatim. A key holding `null` or `[]` is reported
// like any other: it is present, so it is dropped (SPEC §3.9).
//
// format names the target format in the English Message only.
func AppKeyDiagnostics(d *Document, format string) []Diagnostic {
	if len(d.AppKeys) == 0 {
		return nil
	}
	out := make([]Diagnostic, 0, len(d.AppKeys))
	for _, k := range d.AppKeys {
		out = append(out, Diagnostic{
			Severity: Warning,
			Code:     CodeAppKeyUnsupported,
			Path:     "/" + escapePointerToken(k.Key),
			Args:     []string{k.Key},
			Message:  format + " cannot carry an application key — not exported",
		})
	}
	return out
}

// NetworkLabels are the names a lossy writer gives the items inside one
// network: Points[j], Areas[j] and Highlights[j] name the network's points,
// areas and highlights.
type NetworkLabels struct {
	Points, Areas, Highlights []string
}

// LabelNetwork is the label of every item inside network i of d (Dave,
// 2026-11-03): a point, an area or a highlight is labelled by its own name
// (a highlight's name is optional, §3.3.3). An item with no name is labelled
// by an integer unique within the network, "1", "2" and so on, counted in the
// order points, areas, highlights and skipping any integer another item of
// the network is already labelled by. Every in-network item therefore has a
// non-empty label.
func LabelNetwork(d *Document, i int) NetworkLabels {
	n := &d.Networks[i]
	out := NetworkLabels{
		Points:     make([]string, len(n.Points)),
		Areas:      make([]string, len(n.Areas)),
		Highlights: make([]string, len(n.Highlights)),
	}
	for j := range n.Points {
		out.Points[j] = n.Points[j].Name
	}
	for j := range n.Areas {
		out.Areas[j] = n.Areas[j].Name
	}
	for j := range n.Highlights {
		out.Highlights[j] = n.Highlights[j].Name
	}
	taken := map[string]bool{}
	for _, list := range [][]string{out.Points, out.Areas, out.Highlights} {
		for _, l := range list {
			if l != "" {
				taken[l] = true
			}
		}
	}
	next := 1
	for _, list := range [][]string{out.Points, out.Areas, out.Highlights} {
		for j := range list {
			if list[j] != "" {
				continue
			}
			for taken[strconv.Itoa(next)] {
				next++
			}
			list[j] = strconv.Itoa(next)
			taken[list[j]] = true
			next++
		}
	}
	return out
}

// WriteOptions are the options of the three lossy writers, passed to each
// package's WriteWith. The zero value is what each package's Write uses: no
// descriptions.
type WriteOptions struct {
	// Describe returns the description of one item, or "" for none. Nil
	// writes no descriptions.
	//
	// The format has no description key: text about an item is application
	// data in a data record (SPEC §3.10), and only the caller knows which of
	// its records hold that text. GPX, KML and GeoJSON each have one
	// description per item, so the caller turns the item into that text.
	// GPX writes it as <desc>, KML as <description> and GeoJSON as
	// `properties.description`.
	//
	// It is called once for each item the writer writes, in the order the
	// writer writes them, and never for an item the format drops. An error
	// stops the write, and the writer returns it.
	Describe func(DescribedItem) (string, error)
}

// ItemKind names the kind of a [DescribedItem].
type ItemKind string

// The kinds of item a writer can ask [WriteOptions.Describe] about. An
// in-network point or area has the kind of a top-level one; its Path says
// which network holds it.
const (
	ItemFolder    ItemKind = "folder"
	ItemPoint     ItemKind = "point"
	ItemArea      ItemKind = "area"
	ItemTrack     ItemKind = "track"
	ItemPlan      ItemKind = "plan"
	ItemNetwork   ItemKind = "network"
	ItemHighlight ItemKind = "highlight"
)

// DescribedItem is the item a writer asks [WriteOptions.Describe] about.
type DescribedItem struct {
	Kind ItemKind
	// Path is the item's JSON Pointer in the Document, for example
	// "/points/0" or "/networks/1/areas/2".
	Path string
	// Name is the item's own name, "" for none: never a flattened path or a
	// network label.
	Name string
	// Data is the item's data records. A folder has none.
	Data []Record
}

// Description is the description of it, or "" when Describe is nil. An
// error from Describe comes back naming the item's path.
func (o WriteOptions) Description(it DescribedItem) (string, error) {
	if o.Describe == nil {
		return "", nil
	}
	s, err := o.Describe(it)
	if err != nil {
		return "", fmt.Errorf("describe %s: %w", it.Path, err)
	}
	return s, nil
}
