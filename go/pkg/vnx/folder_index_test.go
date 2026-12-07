package vnx

import (
	"fmt"
	"strings"
	"testing"
)

func TestFolderIndexNilAndEmpty(t *testing.T) {
	var nilIdx *FolderIndex
	cases := []struct {
		name string
		fi   *FolderIndex
		doc  *Document
	}{
		{name: "nil receiver", fi: nilIdx, doc: nil},
		{name: "nil document", fi: NewFolderIndex(nil), doc: nil},
		{name: "empty document", fi: NewFolderIndex(&Document{}), doc: &Document{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if path, ok := tc.fi.Path(""); path != "" || !ok {
				t.Fatalf("Path(\"\") = (%q, %v), want (\"\", true)", path, ok)
			}
			if path, ok := tc.fi.Path("missing"); path != "" || ok {
				t.Fatalf("Path(\"missing\") = (%q, %v), want (\"\", false)", path, ok)
			}
			if flat, ok := tc.fi.FlatName("", "Item"); flat != "Item" || !ok {
				t.Fatalf("FlatName(\"\", \"Item\") = (%q, %v), want (\"Item\", true)", flat, ok)
			}
			if flat, ok := tc.fi.FlatName("missing", "Item"); flat != "Item" || ok {
				t.Fatalf("FlatName(\"missing\", \"Item\") = (%q, %v), want (\"Item\", false)", flat, ok)
			}
			if path, ok := FolderPath(tc.doc, ""); path != "" || !ok {
				t.Fatalf("FolderPath(\"\") = (%q, %v), want (\"\", true)", path, ok)
			}
			if flat, ok := FlatName(tc.doc, "", "Item"); flat != "Item" || !ok {
				t.Fatalf("FlatName(\"\") = (%q, %v), want (\"Item\", true)", flat, ok)
			}
		})
	}
}

func TestFolderIndexSemantics(t *testing.T) {
	type want struct {
		folderID string
		path     string
		ok       bool
		flat     string
	}

	tests := []struct {
		name    string
		folders []Folder
		lookups []want
	}{
		{
			name: "normal nesting leaf first then ancestors and sibling",
			folders: []Folder{
				{ID: "r", Name: "Highlands"},
				{ID: "c", Name: "Cairngorms", Parent: "r"},
				{ID: "g", Name: "Ben Macdui", Parent: "c"},
				{ID: "s", Name: "Lairig Ghru", Parent: "c"},
			},
			lookups: []want{
				{folderID: "", path: "", ok: true, flat: "Camp"},
				{folderID: "g", path: "Highlands / Cairngorms / Ben Macdui", ok: true, flat: "Highlands / Cairngorms / Ben Macdui / Camp"},
				{folderID: "c", path: "Highlands / Cairngorms", ok: true, flat: "Highlands / Cairngorms / Camp"},
				{folderID: "r", path: "Highlands", ok: true, flat: "Highlands / Camp"},
				{folderID: "s", path: "Highlands / Cairngorms / Lairig Ghru", ok: true, flat: "Highlands / Cairngorms / Lairig Ghru / Camp"},
				{folderID: "missing", path: "", ok: false, flat: "Camp"},
			},
		},
		{
			name: "empty ancestor name contributes empty segment regardless of lookup order",
			folders: []Folder{
				{ID: "r", Name: ""},
				{ID: "c", Name: "Bar", Parent: "r"},
				{ID: "r2", Name: ""},
				{ID: "c2", Name: "Baz", Parent: "r2"},
			},
			lookups: []want{
				// Root first, then child.
				{folderID: "r", path: "", ok: true, flat: "Camp"},
				{folderID: "c", path: " / Bar", ok: true, flat: " / Bar / Camp"},
				// Child first, then root.
				{folderID: "c2", path: " / Baz", ok: true, flat: " / Baz / Camp"},
				{folderID: "r2", path: "", ok: true, flat: "Camp"},
			},
		},
		{
			name: "missing parent and descendant of missing parent",
			folders: []Folder{
				{ID: "orphan", Name: "Orphan", Parent: "ghost"},
				{ID: "child", Name: "Child", Parent: "orphan"},
			},
			lookups: []want{
				{folderID: "child", path: "", ok: false, flat: "Camp"},
				{folderID: "orphan", path: "", ok: false, flat: "Camp"},
			},
		},
		{
			name: "self cycle two-node cycle and tail into cycle",
			folders: []Folder{
				{ID: "self", Name: "Self", Parent: "self"},
				{ID: "a", Name: "A", Parent: "b"},
				{ID: "b", Name: "B", Parent: "a"},
				{ID: "tail", Name: "Tail", Parent: "a"},
				{ID: "tail2", Name: "Tail2", Parent: "tail"},
			},
			lookups: []want{
				{folderID: "self", path: "", ok: false, flat: "Camp"},
				{folderID: "tail", path: "", ok: false, flat: "Camp"},
				{folderID: "a", path: "", ok: false, flat: "Camp"},
				{folderID: "b", path: "", ok: false, flat: "Camp"},
				{folderID: "tail2", path: "", ok: false, flat: "Camp"},
			},
		},
		{
			name: "duplicate folder IDs use last-wins",
			folders: []Folder{
				{ID: "dup", Name: "First", Parent: "ghost"},
				{ID: "dup", Name: "Second"},
				{ID: "child", Name: "Child", Parent: "dup"},
				{ID: "baddup", Name: "ValidFirst"},
				{ID: "baddup", Name: "BrokenLast", Parent: "ghost"},
			},
			lookups: []want{
				{folderID: "dup", path: "Second", ok: true, flat: "Second / Camp"},
				{folderID: "child", path: "Second / Child", ok: true, flat: "Second / Child / Camp"},
				{folderID: "baddup", path: "", ok: false, flat: "Camp"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := &Document{Folders: tc.folders}
			fi := NewFolderIndex(doc)

			// Run two passes to confirm repeated lookups return identical results.
			for pass := 1; pass <= 2; pass++ {
				for _, w := range tc.lookups {
					gotPath, gotOK := fi.Path(w.folderID)
					if gotPath != w.path || gotOK != w.ok {
						t.Fatalf("pass %d: fi.Path(%q) = (%q, %v), want (%q, %v)",
							pass, w.folderID, gotPath, gotOK, w.path, w.ok)
					}
					gotFlat, gotFlatOK := fi.FlatName(w.folderID, "Camp")
					if gotFlat != w.flat || gotFlatOK != w.ok {
						t.Fatalf("pass %d: fi.FlatName(%q, \"Camp\") = (%q, %v), want (%q, %v)",
							pass, w.folderID, gotFlat, gotFlatOK, w.flat, w.ok)
					}
					// Top-level helpers must match exactly.
					topPath, topOK := FolderPath(doc, w.folderID)
					if topPath != gotPath || topOK != gotOK {
						t.Fatalf("FolderPath(%q) = (%q, %v), want (%q, %v)",
							w.folderID, topPath, topOK, gotPath, gotOK)
					}
					topFlat, topFlatOK := FlatName(doc, w.folderID, "Camp")
					if topFlat != gotFlat || topFlatOK != gotFlatOK {
						t.Fatalf("FlatName(%q, \"Camp\") = (%q, %v), want (%q, %v)",
							w.folderID, topFlat, topFlatOK, gotFlat, gotFlatOK)
					}
				}
			}
		})
	}
}

func TestFolderIndexMemoizationAllocs(t *testing.T) {
	const depth = 10
	folders := make([]Folder, 0, depth+3)
	for i := 0; i < depth; i++ {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("f-%d", i-1)
		}
		folders = append(folders, Folder{
			ID:     fmt.Sprintf("f-%d", i),
			Name:   fmt.Sprintf("Level %d", i),
			Parent: parent,
		})
	}
	folders = append(folders,
		Folder{ID: "cyc-a", Name: "CycleA", Parent: "cyc-b"},
		Folder{ID: "cyc-b", Name: "CycleB", Parent: "cyc-a"},
		Folder{ID: "orphan", Name: "Orphan", Parent: "no-such-parent"},
	)

	fi := NewFolderIndex(&Document{Folders: folders})
	leafID := fmt.Sprintf("f-%d", depth-1)

	// Warm up memoized entries.
	wantLeafPath, ok := fi.Path(leafID)
	if !ok || wantLeafPath == "" {
		t.Fatalf("warmup Path(%q) = (%q, %v), want non-empty ok", leafID, wantLeafPath, ok)
	}
	if _, ok := fi.Path("cyc-a"); ok {
		t.Fatalf("warmup Path(\"cyc-a\") unexpectedly succeeded")
	}
	if _, ok := fi.Path("orphan"); ok {
		t.Fatalf("warmup Path(\"orphan\") unexpectedly succeeded")
	}

	var sinkPath string
	var sinkOK bool

	for _, id := range []string{"", leafID, "f-0", "cyc-a", "cyc-b", "orphan", "missing"} {
		allocs := testing.AllocsPerRun(100, func() {
			sinkPath, sinkOK = fi.Path(id)
		})
		if allocs != 0 {
			t.Errorf("repeated fi.Path(%q) allocated %.1f allocs/run, want 0", id, allocs)
		}
	}

	// Root FlatName returns name directly without allocating.
	if allocs := testing.AllocsPerRun(100, func() {
		sinkPath, sinkOK = fi.FlatName("", "Summit")
	}); allocs != 0 {
		t.Errorf("repeated fi.FlatName(\"\", \"Summit\") allocated %.1f allocs/run, want 0", allocs)
	}

	// Nested FlatName allocates at most the single joined string, never the folder map.
	if allocs := testing.AllocsPerRun(100, func() {
		sinkPath, sinkOK = fi.FlatName(leafID, "Summit")
	}); allocs > 1 {
		t.Errorf("repeated fi.FlatName(%q, \"Summit\") allocated %.1f allocs/run, want <= 1", leafID, allocs)
	}

	_, _ = sinkPath, sinkOK
}

func TestFolderIndexLargeDocument(t *testing.T) {
	const (
		numFolders = 1000
		numItems   = 10000
		branchLen  = 20
	)
	folders := make([]Folder, numFolders)
	for i := 0; i < numFolders; i++ {
		parent := ""
		if i%branchLen != 0 {
			parent = fmt.Sprintf("f-%d", i-1)
		}
		folders[i] = Folder{
			ID:     fmt.Sprintf("f-%d", i),
			Name:   fmt.Sprintf("F%d", i),
			Parent: parent,
		}
	}

	fi := NewFolderIndex(&Document{Folders: folders})
	for i := 0; i < numItems; i++ {
		fIdx := i % numFolders
		id := folders[fIdx].ID
		itemName := fmt.Sprintf("Item%d", i)

		got, ok := fi.FlatName(id, itemName)
		if !ok {
			t.Fatalf("item %d (folder %q): FlatName returned ok=false", i, id)
		}
		depth := (fIdx % branchLen) + 1
		if wantSeps := depth; strings.Count(got, PathSeparator) != wantSeps {
			t.Fatalf("item %d (folder %q): got %q with %d separators, want %d",
				i, id, got, strings.Count(got, PathSeparator), wantSeps)
		}
		if !strings.HasSuffix(got, PathSeparator+itemName) {
			t.Fatalf("item %d (folder %q): got %q, want suffix %q", i, id, got, PathSeparator+itemName)
		}
	}
}
