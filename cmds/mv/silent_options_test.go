package mvcmd

import (
	"path/filepath"
	"testing"
)

func TestBackupNilMakesExistingBackup(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "src"), "new")
	write(t, filepath.Join(dir, "dst"), "old")
	_, errb, code := runTool(t, dir, "--backup=nil", "src", "dst")
	if code != 0 {
		t.Fatalf("mv --backup=nil failed: code=%d err=%q", code, errb)
	}
	if got := read(t, filepath.Join(dir, "dst~")); got != "old" {
		t.Fatalf("mv --backup=nil did not preserve old dst in dst~: %q", got)
	}
	if got := read(t, filepath.Join(dir, "dst")); got != "new" {
		t.Fatalf("dst = %q, want new", got)
	}
}

func TestSuffixWithoutBackupRefused(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "src"), "new")
	write(t, filepath.Join(dir, "dst"), "old")
	_, errb, code := runTool(t, dir, "-S", ".bak", "src", "dst")
	if code == 0 {
		t.Fatalf("mv -S .bak without -b succeeded (stderr=%q), want refusal", errb)
	}
	if got := read(t, filepath.Join(dir, "dst")); got != "old" {
		t.Fatalf("dst overwritten to %q on refused -S without -b", got)
	}
	if got := read(t, filepath.Join(dir, "src")); got != "new" {
		t.Fatalf("src changed to %q on refused -S without -b", got)
	}
}
