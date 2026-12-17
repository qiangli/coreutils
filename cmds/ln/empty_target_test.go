package lncmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/qiangli/coreutils/pkg/emptylink"
)

// POSIX.1-2016: ln -s acts as symlink(source_file, target), and symlink()
// does not validate path1, so an empty source operand makes an empty
// symbolic link. Linux refuses to store one; the link ln makes there must
// still read as empty and fail pathname resolution with ENOENT (XBD 4.13).
func TestLnSymbolicEmptyTarget(t *testing.T) {
	requireSymlinks(t)
	dir := t.TempDir()
	_, errOut, code := runTool(t, dir, "-s", "", "emptysymlink")
	if code != 0 || errOut != "" {
		t.Fatalf("ln -s \"\" emptysymlink = stderr %q code %d", errOut, code)
	}
	link := filepath.Join(dir, "emptysymlink")
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("emptysymlink is not a symbolic link: %v", err)
	}
	if target, err := emptylink.Readlink(link); err != nil || target != "" {
		t.Fatalf("link contents = %q err=%v; want empty", target, err)
	}
	// The host may take either outcome the standard allows: ENOENT, or the
	// directory containing the link.
	if si, err := os.Stat(link); err == nil {
		if !si.IsDir() {
			t.Fatalf("empty link resolved to a non-directory")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("resolution through the empty link = %v; want ENOENT", err)
	}
	// A second ln -s "" on the same name is refused as for any existing file.
	if _, _, code := runTool(t, dir, "-s", "", "emptysymlink"); code == 0 {
		t.Fatal("ln -s over an existing link succeeded without -f")
	}
}
