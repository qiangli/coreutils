package destguard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreatedComparesEntriesNotOnlyNames(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	if err := os.WriteFile(path("caf\u00e9"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path("caf\u00e9"), path("other")); err != nil {
		t.Skip(err)
	}
	var made Created
	if _, ok := made.Find(path("caf\u00e9")); ok {
		t.Error("an older file was reported as just created")
	}
	made.Add(path("caf\u00e9"), nil)
	if _, ok := made.Find(path("caf\u00e9")); !ok {
		t.Error("created entry not found")
	}
	if _, ok := made.Find(path("other")); ok {
		t.Error("another hard link to the file was reported as just created")
	}
	// Other spellings are the same entry only where the file system says so.
	for _, spelling := range []string{"CAF\u00c9", "cafe\u0301"} {
		_, err := os.Lstat(path(spelling))
		if _, ok := made.Find(path(spelling)); ok != (err == nil) {
			t.Errorf("Find(%q)=%v, entry exists=%v", spelling, ok, err == nil)
		}
	}
}
