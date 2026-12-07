package vnx

import (
	"fmt"
	"testing"
	"time"
)

// #2525: resolveParents must be linear in the folder count so a long folder
// chain does not hang the scan, while still clearing the first folder (in
// document order) of every loop.
func TestResolveParents_LongChainIsLinear(t *testing.T) {
	const chainLen = 100_000
	folders := make([]Folder, 0, chainLen+3)
	paths := make([]string, 0, chainLen+3)
	for i := 0; i < chainLen; i++ {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("f%d", i-1)
		}
		folders = append(folders, Folder{ID: fmt.Sprintf("f%d", i), Parent: parent})
		paths = append(paths, fmt.Sprintf("/folders/%d", i))
	}
	// Append a 3-node loop after the chain.
	base := chainLen
	folders = append(folders,
		Folder{ID: "loop-a", Parent: "loop-c"},
		Folder{ID: "loop-b", Parent: "loop-a"},
		Folder{ID: "loop-c", Parent: "loop-b"},
	)
	paths = append(paths,
		fmt.Sprintf("/folders/%d", base),
		fmt.Sprintf("/folders/%d", base+1),
		fmt.Sprintf("/folders/%d", base+2),
	)

	start := time.Now()
	got, diags := resolveParents(folders, paths, nil)
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("resolveParents on %d-folder chain took %v, want < 2s", chainLen, elapsed)
	}
	if len(diags) != 1 || diags[0].Code != CodeFolderParentLoop || diags[0].Path != fmt.Sprintf("/folders/%d/parent", base) {
		t.Fatalf("diags = %+v, want 1 CodeFolderParentLoop at /folders/%d/parent", diags, base)
	}
	if got[base].Parent != "" || got[base+1].Parent != "loop-a" || got[base+2].Parent != "loop-b" {
		t.Errorf("loop parents = (%q, %q, %q), want (\"\", \"loop-a\", \"loop-b\")",
			got[base].Parent, got[base+1].Parent, got[base+2].Parent)
	}
}

// #2525: a tail node at index 0 leading into a later loop {4, 5} must not
// reorder diagnostics ahead of an earlier loop {1, 2}, and must not be cleared.
func TestResolveParents_MultipleLoopsDocumentOrder(t *testing.T) {
	folders := []Folder{
		{ID: "tail", Parent: "b1"},
		{ID: "a1", Parent: "a2"},
		{ID: "a2", Parent: "a1"},
		{ID: "self", Parent: "self"},
		{ID: "b1", Parent: "b2"},
		{ID: "b2", Parent: "b1"},
	}
	paths := []string{"/folders/0", "/folders/1", "/folders/2", "/folders/3", "/folders/4", "/folders/5"}

	got, diags := resolveParents(folders, paths, nil)
	wantPaths := []string{"/folders/1/parent", "/folders/3/parent", "/folders/4/parent"}
	if len(diags) != len(wantPaths) {
		t.Fatalf("got %d diags (%+v), want %d", len(diags), diags, len(wantPaths))
	}
	for i, wp := range wantPaths {
		if diags[i].Code != CodeFolderParentLoop || diags[i].Path != wp {
			t.Errorf("diag[%d] = %+v, want CodeFolderParentLoop at %s", i, diags[i], wp)
		}
	}
	if got[0].Parent != "b1" {
		t.Errorf("tail parent = %q, want \"b1\" (tail leads into loop, not in it)", got[0].Parent)
	}
	if got[1].Parent != "" || got[2].Parent != "a1" || got[3].Parent != "" || got[4].Parent != "" || got[5].Parent != "b1" {
		t.Errorf("unexpected parents: %+v", got)
	}
}
