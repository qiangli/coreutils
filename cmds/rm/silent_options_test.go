package rmcmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOneFileSystemRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "keep")
	if err := os.WriteFile(target, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runTool(t, dir, "--one-file-system", "-r", target)
	if code == 0 {
		t.Fatalf("rm --one-file-system succeeded (stderr=%q), want refusal", errb)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "precious" {
		t.Fatalf("target removed or changed on refused rm --one-file-system: %q (err=%v)", got, err)
	}
}
