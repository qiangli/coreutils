package cpcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiangli/coreutils/tool"
)

func TestBackupUnsupportedControlsRefused(t *testing.T) {
	for _, ctrl := range []string{"numbered", "t", "existing", "nil", "bogus"} {
		t.Run(ctrl, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "src"), "new")
			write(t, filepath.Join(dir, "dst"), "old")
			_, errb, code := runTool(t, dir, "--backup="+ctrl, "src", "dst")
			if code == 0 {
				t.Fatalf("cp --backup=%s succeeded (stderr=%q), want refusal", ctrl, errb)
			}
			if got := read(t, filepath.Join(dir, "dst")); got != "old" {
				t.Fatalf("dst modified to %q on refused --backup=%s", got, ctrl)
			}
		})
	}
	t.Run("none makes no backup", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "src"), "new")
		write(t, filepath.Join(dir, "dst"), "old")
		_, errb, code := runTool(t, dir, "--backup=none", "src", "dst")
		if code != 0 {
			t.Fatalf("cp --backup=none failed: code=%d err=%q", code, errb)
		}
		if _, err := os.Stat(filepath.Join(dir, "dst~")); err == nil {
			t.Fatal("cp --backup=none created dst~")
		}
	})
}

func TestSuffixWithoutBackupRefused(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "src"), "new")
	write(t, filepath.Join(dir, "dst"), "old")
	_, errb, code := runTool(t, dir, "-S", ".bak", "src", "dst")
	if code == 0 {
		t.Fatalf("cp -S .bak without -b succeeded (stderr=%q), want refusal", errb)
	}
	if got := read(t, filepath.Join(dir, "dst")); got != "old" {
		t.Fatalf("dst overwritten to %q on refused -S without -b", got)
	}
}

func TestPreserveLinksRefusesHardLinksOnlyWhenPresent(t *testing.T) {
	// With hard links in source tree: refuse -a, -d, --preserve=links without writing dst.
	for _, flag := range []string{"-a", "-d", "--preserve=links"} {
		t.Run("with_hardlink_"+flag, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src")
			dst := filepath.Join(dir, "dst")
			if err := os.MkdirAll(src, 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(src, "a"), "same")
			if err := os.Link(filepath.Join(src, "a"), filepath.Join(src, "b")); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
			args := []string{flag, "src", "dst"}
			if flag == "-d" || flag == "--preserve=links" {
				args = []string{"-R", flag, "src", "dst"}
			}
			_, errb, code := runTool(t, dir, args...)
			if code == 0 {
				t.Fatalf("cp %v succeeded on hard-linked tree (stderr=%q), want refusal", args, errb)
			}
			if _, err := os.Stat(dst); err == nil {
				t.Fatalf("dst created despite refused cp %v", args)
			}
		})
	}
	// Without hard links: cp -a keeps working.
	t.Run("without_hardlink_-a", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(src, "a"), "one")
		write(t, filepath.Join(src, "b"), "two")
		_, errb, code := runTool(t, dir, "-a", "src", "dst")
		if code != 0 {
			t.Fatalf("cp -a without hard links failed: code=%d err=%q", code, errb)
		}
		if got := read(t, filepath.Join(dir, "dst", "a")); got != "one" {
			t.Fatalf("dst/a = %q, want one", got)
		}
	})
}

func TestSymlinkRecursiveRelativeRefused(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "file"), "hello")
	_, errb, code := runTool(t, dir, "-s", "-R", "src", "dst")
	if code == 0 {
		t.Fatalf("cp -s -R with relative source succeeded (stderr=%q), want refusal", errb)
	}
	if _, err := os.Lstat(filepath.Join(dir, "dst")); err == nil {
		t.Fatal("dst created despite refused cp -s -R with relative source")
	}
}

// cp -a looks for hard links before it copies. The look must stay cheap: a
// folder of many files may not be compared file against file.
func TestPreserveLinksLookStaysCheap(t *testing.T) {
	dir := t.TempDir()
	const files = 20000
	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range files {
		name := filepath.Join(dir, "src", fmt.Sprintf("f%d", i))
		if err := os.WriteFile(name, []byte(strings.Repeat("x", i%977)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rc := &tool.RunContext{Dir: dir}
	c := &copier{rc: rc, paths: newPathResolver(rc), recursive: true}
	start := time.Now()
	if dup, found := c.findHardLink([]string{"src"}); found {
		t.Fatalf("found a hard link %q where there is none", dup)
	}
	t.Logf("%d files in %s", files, time.Since(start))
	if c.linkChecks > files {
		t.Fatalf("%d comparisons for %d files", c.linkChecks, files)
	}
}
