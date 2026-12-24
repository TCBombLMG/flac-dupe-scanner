package main

import (
	"os"
	"path/filepath"
	"testing"
)

// makeFLAC writes a fake "FLAC" file (content is arbitrary bytes — the
// scanner only looks at size + hash, like the real plugin).
func makeFLAC(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindDuplicates(t *testing.T) {
	dir := t.TempDir()
	a := make([]byte, 5000)
	for i := range a {
		a[i] = byte(i % 251)
	}
	b := make([]byte, 5000) // same size, different content
	copy(b, a)
	b[4999] ^= 0xff

	makeFLAC(t, dir, "Artist/Album/track1.flac", a)
	makeFLAC(t, dir, "Backup/copy-of-track1.flac", a) // exact duplicate of track1
	makeFLAC(t, dir, "Artist/Album/track2.flac", b)   // same size, NOT a duplicate
	makeFLAC(t, dir, "Artist/Album/small.flac", []byte("tiny"))
	makeFLAC(t, dir, "Artist/Album/not-audio.txt", a) // ignored: not .flac

	records, err := CollectFLAC(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range records {
		records[i].GuestPath = ""
	}
	if len(records) != 4 {
		t.Fatalf("expected 4 FLAC records, got %d: %+v", len(records), records)
	}

	groups, errs := FindDuplicates(records, map[string]string{})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(groups) != 1 {
		t.Fatalf("expected 1 duplicate group, got %d: %+v", len(groups), groups)
	}
	g := groups[0]
	if len(g.Duplicates) != 1 {
		t.Fatalf("expected 1 duplicate file in group, got %d", len(g.Duplicates))
	}
	if g.WastedBytes != 5000 {
		t.Fatalf("expected 5000 wasted bytes, got %d", g.WastedBytes)
	}
	// Keeper must be the alphabetically-first path.
	if filepath.Base(g.Keeper.Path) != "track1.flac" {
		t.Fatalf("unexpected keeper: %s", g.Keeper.Path)
	}
}

func TestBuildReport(t *testing.T) {
	rep := BuildReport([]int{1}, 10, nil, nil, 123)
	if rep.FilesScanned != 10 || rep.TotalDuplicate != 0 || rep.WastedBytes != 0 {
		t.Fatalf("bad report: %+v", rep)
	}
	if rep.Groups == nil {
		t.Fatal("Groups must be an empty slice, not nil (JSON marshals as [])")
	}
}
