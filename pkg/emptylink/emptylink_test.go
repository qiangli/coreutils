package emptylink

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// refuseEmpty stands for the Linux kernel: symlink("", path) is ENOENT.
func refuseEmpty(t *testing.T) {
	t.Helper()
	orig := osSymlink
	osSymlink = func(target, link string) error {
		if target == "" {
			return &os.LinkError{Op: "symlink", Old: target, New: link, Err: syscall.ENOENT}
		}
		return orig(target, link)
	}
	t.Cleanup(func() { osSymlink = orig })
}

func skipWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privilege on Windows")
	}
}

func TestEmptyTargetOnRefusingHost(t *testing.T) {
	skipWindows(t)
	refuseEmpty(t)
	link := filepath.Join(t.TempDir(), "emptysymlink")
	if err := Symlink("", link); err != nil {
		t.Fatalf("Symlink(\"\"): %v", err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("not a symbolic link: %v %v", fi, err)
	}
	got, err := Readlink(link)
	if err != nil || got != "" {
		t.Fatalf("Readlink = %q, %v; want empty", got, err)
	}
	// Resolution through the link fails with ENOENT, for the link itself
	// and for a pathname that continues past it.
	for _, p := range []string{link, filepath.Join(link, "x")} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(%s) = %v; want ENOENT", p, err)
		}
	}
	if _, err := os.OpenFile(link, os.O_CREATE|os.O_WRONLY, 0o644); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("create through the link = %v; want ENOENT", err)
	}
}

// The host's own answer is kept wherever it gives one (macOS, the BSDs).
func TestEmptyTargetOnAcceptingHost(t *testing.T) {
	skipWindows(t)
	link := filepath.Join(t.TempDir(), "emptysymlink")
	if err := Symlink("", link); err != nil {
		t.Fatalf("Symlink(\"\"): %v", err)
	}
	raw, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" && raw != "" {
		t.Errorf("darwin stores the empty link natively; got %q", raw)
	}
	if got, _ := Readlink(link); got != "" {
		t.Errorf("Readlink = %q; want empty", got)
	}
}

func TestMissingParentStaysAnError(t *testing.T) {
	skipWindows(t)
	refuseEmpty(t)
	link := filepath.Join(t.TempDir(), "nodir", "emptysymlink")
	if err := Symlink("", link); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Symlink into a missing directory = %v; want ENOENT", err)
	}
	if _, err := os.Lstat(link); err == nil {
		t.Fatal("a link was created")
	}
}

func TestExistingLinkStaysAnError(t *testing.T) {
	skipWindows(t)
	refuseEmpty(t)
	link := filepath.Join(t.TempDir(), "emptysymlink")
	if err := os.WriteFile(link, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Symlink("", link); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Symlink over a file = %v; want EEXIST", err)
	}
}

func TestOrdinaryTargetUntouched(t *testing.T) {
	skipWindows(t)
	refuseEmpty(t)
	link := filepath.Join(t.TempDir(), "l")
	if err := Symlink("some/where", link); err != nil {
		t.Fatal(err)
	}
	if got, _ := Readlink(link); got != "some/where" {
		t.Errorf("Readlink = %q", got)
	}
	if _, err := Readlink(filepath.Join(t.TempDir(), "absent")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Readlink(absent) = %v", err)
	}
}

func TestThrough(t *testing.T) {
	skipWindows(t)
	refuseEmpty(t)
	dir := t.TempDir()
	if err := Symlink("", filepath.Join(dir, "empty")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub", filepath.Join(dir, "plain")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"empty/tmp/file", true},
		{"empty/file", true},
		{"empty", false}, // the link itself is the last component
		{"sub/missing", false},
		{"plain/missing", false},
		{"missing/file", false},
	} {
		if got := Through(filepath.Join(dir, tc.path)); got != tc.want {
			t.Errorf("Through(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
