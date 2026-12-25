package lncmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSuffixWithoutBackupRefused(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "src"), "new")
	write(t, filepath.Join(dir, "dst"), "old")
	_, errb, code := runTool(t, dir, "-f", "-S", ".bak", "src", "dst")
	if code == 0 {
		t.Fatalf("ln -f -S .bak without -b succeeded (stderr=%q), want refusal", errb)
	}
	got, err := os.ReadFile(filepath.Join(dir, "dst"))
	if err != nil || string(got) != "old" {
		t.Fatalf("dst overwritten to %q (err=%v) on refused -S without -b", got, err)
	}
}
