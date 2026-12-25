package installcmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupControlRefused(t *testing.T) {
	for _, ctrl := range []string{"numbered", "t", "existing", "nil"} {
		t.Run(ctrl, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "src"), []byte("new"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "dst"), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, errb, code := runTool(t, dir, "--backup="+ctrl, "src", "dst")
			if code == 0 {
				t.Fatalf("install --backup=%s succeeded (stderr=%q), want refusal", ctrl, errb)
			}
			got, err := os.ReadFile(filepath.Join(dir, "dst"))
			if err != nil || string(got) != "old" {
				t.Fatalf("dst modified to %q (err=%v)", got, err)
			}
		})
	}
}

func TestSuffixWithoutBackupRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "src"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dst"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runTool(t, dir, "-S", ".bak", "src", "dst")
	if code == 0 {
		t.Fatalf("install -S .bak without -b succeeded (stderr=%q), want refusal", errb)
	}
	got, err := os.ReadFile(filepath.Join(dir, "dst"))
	if err != nil || string(got) != "old" {
		t.Fatalf("dst overwritten to %q (err=%v)", got, err)
	}
}
