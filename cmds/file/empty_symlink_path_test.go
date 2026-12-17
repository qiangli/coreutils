package filecmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/pkg/emptylink"
)

// XBD 4.13: a pathname that resolves through an empty symbolic link either
// fails or uses the directory containing the link. Where it fails, file
// reports a resolution error (diagnostic on standard error, nothing on
// standard output, non-zero exit status), as the other utilities do. An
// ordinary missing operand keeps the XCU file rule: "cannot open" on
// standard output and exit status 0.
func TestPathThroughEmptySymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privilege on Windows")
	}
	dir := t.TempDir()
	if err := emptylink.Symlink("", filepath.Join(dir, "emptysymlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "tmp/f", []byte("x\n"))

	out, errb, code := invoke(t, dir, "", "-i", "emptysymlink/tmp/f")
	if _, err := os.Stat(filepath.Join(dir, "emptysymlink/tmp/f")); err == nil {
		// The host resolves the empty link to its directory.
		if code != 0 || errb != "" || !strings.Contains(out, "emptysymlink/tmp/f: regular file") {
			t.Fatalf("out=%q err=%q code=%d", out, errb, code)
		}
		return
	}
	if code == 0 || out != "" || !strings.Contains(errb, "emptysymlink/tmp/f") {
		t.Fatalf("out=%q err=%q code=%d, want empty stdout, a diagnostic and non-zero", out, errb, code)
	}

	// A later operand is still processed; the status stays non-zero.
	out, errb, code = invoke(t, dir, "", "-i", "emptysymlink/tmp/f", "tmp/f")
	if code == 0 || out != "tmp/f: regular file\n" || errb == "" {
		t.Fatalf("out=%q err=%q code=%d", out, errb, code)
	}

	// The link itself, and an ordinary missing operand, are unchanged.
	out, errb, code = invoke(t, dir, "", "-h", "emptysymlink")
	if code != 0 || errb != "" || out != "emptysymlink: symbolic link to \n" {
		t.Fatalf("out=%q err=%q code=%d", out, errb, code)
	}
	out, errb, code = invoke(t, dir, "", "tmp/missing")
	if code != 0 || errb != "" || !strings.Contains(out, "tmp/missing: cannot open") {
		t.Fatalf("out=%q err=%q code=%d", out, errb, code)
	}
}
