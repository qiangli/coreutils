package lscmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qiangli/coreutils/pkg/emptylink"
	"github.com/qiangli/coreutils/tool"
)

// runToolAt is the canonical test harness shape for cmds packages,
// with an explicit working directory.
func runToolAt(t *testing.T, dir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	rc := &tool.RunContext{
		Ctx:   context.Background(),
		Dir:   dir,
		Stdio: tool.Stdio{In: strings.NewReader(""), Out: &out, Err: &errb},
	}
	code = cmd.Run(rc, args)
	return out.String(), errb.String(), code
}

func runTool(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	return runToolAt(t, t.TempDir(), args...)
}

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mkTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "b.txt", "bb")
	write(t, dir, "a.txt", "a")
	write(t, dir, ".hidden", "h")
	return dir
}

func TestDefaultSortAndOnePerLine(t *testing.T) {
	dir := mkTree(t)
	want := "a.txt\nb.txt\n"
	out, _, code := runToolAt(t, dir)
	if code != 0 || out != want {
		t.Errorf("ls = (%q, %d), want (%q, 0)", out, code, want)
	}
	// -1 is the default; output identical.
	out1, _, code1 := runToolAt(t, dir, "-1")
	if code1 != 0 || out1 != want {
		t.Errorf("ls -1 = (%q, %d), want (%q, 0)", out1, code1, want)
	}
}

func TestAllAndAlmostAll(t *testing.T) {
	dir := mkTree(t)
	out, _, code := runToolAt(t, dir, "-a")
	if code != 0 || out != ".\n..\n.hidden\na.txt\nb.txt\n" {
		t.Errorf("ls -a = (%q, %d)", out, code)
	}
	out, _, code = runToolAt(t, dir, "-A")
	if code != 0 || out != ".hidden\na.txt\nb.txt\n" {
		t.Errorf("ls -A = (%q, %d)", out, code)
	}
	// GNU last-one-wins: -A after -a means almost-all.
	out, _, _ = runToolAt(t, dir, "-a", "-A")
	if out != ".hidden\na.txt\nb.txt\n" {
		t.Errorf("ls -a -A = %q, want almost-all behavior", out)
	}
	out, _, _ = runToolAt(t, dir, "-A", "-a")
	if !strings.HasPrefix(out, ".\n..\n") {
		t.Errorf("ls -A -a = %q, want all behavior", out)
	}
}

func TestAllUnsortedCluster(t *testing.T) {
	dir := mkTree(t)
	out, errb, code := runToolAt(t, dir, "-aU")
	if code != 0 || errb != "" {
		t.Fatalf("ls -aU: code=%d err=%q", code, errb)
	}
	for _, name := range []string{".", "..", ".hidden", "a.txt", "b.txt"} {
		if !strings.Contains(out, name+"\n") {
			t.Fatalf("ls -aU output missing %q:\n%s", name, out)
		}
	}
}

func TestSortNonePreservesDirectoryOrder(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b~", "a", "link", "dir"} {
		path := filepath.Join(dir, name)
		if name == "dir" {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := f.Readdirnames(-1)
	if closeErr := f.Close(); err != nil {
		t.Fatal(err)
	} else if closeErr != nil {
		t.Fatal(closeErr)
	}
	out, errb, code := runToolAt(t, dir, "--sort=none")
	if code != 0 || errb != "" {
		t.Fatalf("ls --sort=none: code=%d err=%q", code, errb)
	}
	got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ls --sort=none = %q, want directory order %q", got, want)
	}
}

func TestReverse(t *testing.T) {
	dir := mkTree(t)
	out, _, code := runToolAt(t, dir, "-r")
	if code != 0 || out != "b.txt\na.txt\n" {
		t.Errorf("ls -r = (%q, %d)", out, code)
	}
}

func TestSortTime(t *testing.T) {
	dir := t.TempDir()
	old := write(t, dir, "old", "x")
	write(t, dir, "new", "y")
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	out, _, code := runToolAt(t, dir, "-t")
	if code != 0 || out != "new\nold\n" {
		t.Errorf("ls -t = (%q, %d), want newest first", out, code)
	}
	out, _, _ = runToolAt(t, dir, "-tr")
	if out != "old\nnew\n" {
		t.Errorf("ls -tr = %q", out)
	}
}

func TestSortSize(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "small", "1")
	write(t, dir, "big", "123456")
	write(t, dir, "mid", "123")
	out, _, code := runToolAt(t, dir, "-S")
	if code != 0 || out != "big\nmid\nsmall\n" {
		t.Errorf("ls -S = (%q, %d), want largest first", out, code)
	}
}

func TestDirectoryFlag(t *testing.T) {
	dir := mkTree(t)
	out, _, code := runToolAt(t, dir, "-d", ".")
	if code != 0 || out != ".\n" {
		t.Errorf("ls -d . = (%q, %d), want \".\\n\"", out, code)
	}
}

func TestMixedOperandsHeaders(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "f", "x")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, sub, "inner", "y")
	out, _, code := runToolAt(t, dir, "f", "sub")
	want := "f\n\nsub:\ninner\n"
	if code != 0 || out != want {
		t.Errorf("ls f sub = (%q, %d), want (%q, 0)", out, code, want)
	}
	// Single dir operand, no -R: no header.
	out, _, _ = runToolAt(t, dir, "sub")
	if out != "inner\n" {
		t.Errorf("ls sub = %q, want \"inner\\n\"", out)
	}
}

func TestRecursive(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "top", "x")
	write(t, sub, "mid", "y")
	out, _, code := runToolAt(t, dir, "-R", ".")
	want := ".:\nsub\ntop\n\n./sub:\ndeep\nmid\n\n./sub/deep:\n"
	if code != 0 || out != want {
		t.Errorf("ls -R . = (%q, %d), want (%q, 0)", out, code, want)
	}

	t.Run("stdout_failure_closure", testLSStdoutFailureClosure)
}

func TestLSClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	dir := t.TempDir()
	for _, ignored := range []bool{false, true} {
		var stderr bytes.Buffer
		rc := &tool.RunContext{
			Ctx: context.Background(), Dir: dir, Env: []string{"LC_ALL=C"}, SIGPIPEIgnored: ignored,
			Stdio: tool.Stdio{Out: &lsFaultWriter{err: io.ErrClosedPipe}, Err: &stderr},
		}
		code := cmd.Run(rc, []string{"-la", "."})
		if !ignored && (code != 0 || stderr.Len() != 0) {
			t.Errorf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, stderr.String())
		}
		if ignored && (code != 1 || !strings.Contains(stderr.String(), "ls: write error: "+io.ErrClosedPipe.Error())) {
			t.Errorf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a closed-pipe diagnostic", code, stderr.String())
		}
	}
}

type lsFaultWriter struct {
	buf       bytes.Buffer
	failAfter int
	calls     int
	short     bool
	err       error
}

func (w *lsFaultWriter) Write(p []byte) (int, error) {
	if w.calls < w.failAfter {
		w.calls++
		return w.buf.Write(p)
	}
	w.calls++
	if w.short {
		if len(p) == 0 {
			return 0, nil
		}
		n := len(p) - 1
		_, _ = w.buf.Write(p[:n])
		return n, nil
	}
	return 0, w.err
}

func testLSStdoutFailureClosure(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "alpha", "a")
	write(t, dir, "beta", "bb")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "sub"), "child", "c")

	runFault := func(t *testing.T, out *lsFaultWriter, args ...string) (string, int) {
		t.Helper()
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx: context.Background(), Dir: dir,
			Stdio: tool.Stdio{In: strings.NewReader(""), Out: out, Err: &errb},
		}
		code := cmd.Run(rc, args)
		if code == 0 {
			t.Fatalf("code=0 stdout=%q stderr=%q", out.buf.String(), errb.String())
		}
		if got := strings.Count(errb.String(), "ls: write error:"); got != 1 {
			t.Fatalf("write-error diagnostics=%d, want 1: %q", got, errb.String())
		}
		return errb.String(), code
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"single", []string{"-1"}},
		{"long", []string{"-l"}},
		{"columns", []string{"-C", "-w", "40"}},
		{"commas", []string{"-m", "-w", "40"}},
		{"quoting_and_indicators", []string{"-QF"}},
		{"recursive_heading", []string{"-R", "."}},
	} {
		t.Run("immediate_"+tc.name, func(t *testing.T) {
			injected := errors.New("injected stdout failure")
			out := &lsFaultWriter{err: injected}
			stderr, _ := runFault(t, out, tc.args...)
			if !strings.Contains(strings.ToLower(stderr), injected.Error()) || out.calls != 1 {
				t.Fatalf("calls=%d stderr=%q", out.calls, stderr)
			}
		})
	}

	t.Run("short_long", func(t *testing.T) {
		out := &lsFaultWriter{short: true}
		stderr, _ := runFault(t, out, "-l")
		if !strings.Contains(strings.ToLower(stderr), io.ErrShortWrite.Error()) || out.calls != 1 {
			t.Fatalf("calls=%d stderr=%q", out.calls, stderr)
		}
	})

	t.Run("short_long_symlink_target", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation needs privileges on windows")
		}
		if err := os.Symlink("alpha", filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		out := &lsFaultWriter{failAfter: 3, short: true}
		stderr, _ := runFault(t, out, "-l", "link")
		if !strings.Contains(strings.ToLower(stderr), io.ErrShortWrite.Error()) ||
			!strings.Contains(out.buf.String(), "link -> alpha") {
			t.Fatalf("stdout=%q stderr=%q", out.buf.String(), stderr)
		}
	})

	t.Run("late_multiple_directory_continuation", func(t *testing.T) {
		other := filepath.Join(dir, "other")
		if err := os.Mkdir(other, 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, other, "second", "2")
		out := &lsFaultWriter{failAfter: 3, err: errors.New("late stdout failure")}
		stderr, _ := runFault(t, out, "sub", "other")
		if !strings.Contains(strings.ToLower(stderr), "late stdout failure") ||
			!strings.Contains(out.buf.String(), "other:\nsecond\n\n") || out.calls != 4 {
			t.Fatalf("calls=%d stdout=%q stderr=%q", out.calls, out.buf.String(), stderr)
		}
	})

	t.Run("late_recursive_continuation", func(t *testing.T) {
		recursiveRoot := filepath.Join(dir, "recursive-root")
		if err := os.MkdirAll(filepath.Join(recursiveRoot, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, recursiveRoot, "top", "t")
		write(t, filepath.Join(recursiveRoot, "nested"), "deep", "d")
		out := &lsFaultWriter{failAfter: 4, err: errors.New("recursive stdout failure")}
		stderr, _ := runFault(t, out, "-R", "recursive-root")
		if !strings.Contains(strings.ToLower(stderr), "recursive stdout failure") ||
			!strings.Contains(out.buf.String(), "recursive-root:\nnested\ntop\n\n") || out.calls != 5 {
			t.Fatalf("calls=%d stdout=%q stderr=%q", out.calls, out.buf.String(), stderr)
		}
	})
}

func TestLongFormat(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "f", "hello")
	out, _, code := runToolAt(t, dir, "-l")
	if code != 0 {
		t.Fatalf("ls -l code = %d", code)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("ls -l lines = %q", lines)
	}
	if !regexp.MustCompile(`^total \d+$`).MatchString(lines[0]) {
		t.Errorf("ls -l total line = %q", lines[0])
	}
	// mode nlink owner group size month day time name
	if !regexp.MustCompile(`^[-dl][rwxsStT-]{9} +\d+ .* 5 [A-Z][a-z]{2} [ \d]\d [ \d\d:]{5} f$`).MatchString(lines[1]) {
		t.Errorf("ls -l entry line = %q", lines[1])
	}
	if runtime.GOOS != "windows" && !strings.HasPrefix(lines[1], "-rw-") {
		t.Errorf("ls -l mode = %q, want -rw- prefix", lines[1])
	}
}

// TestTZEnvironmentShiftsLongFormatTimestamp is the POSIX VSC ls TP46
// regression: TZ must be honored per-invocation when rendering -l
// timestamps, including the POSIX offset-only forms ("EST5", "UTC0")
// that GNU/glibc accepts but Go's time.LoadLocation does not recognize
// as an IANA zoneinfo name (see tz.go's parsePosixTZ).
func TestTZEnvironmentShiftsLongFormatTimestamp(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "example.c", "")
	mtime := time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	run := func(tz string) string {
		t.Helper()
		var out, errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:   context.Background(),
			Dir:   dir,
			Env:   []string{"TZ=" + tz},
			Stdio: tool.Stdio{In: strings.NewReader(""), Out: &out, Err: &errb},
		}
		code := cmd.Run(rc, []string{"-l", "example.c"})
		if code != 0 {
			t.Fatalf("TZ=%s: exit %d, stderr %q", tz, code, errb.String())
		}
		return out.String()
	}

	if utc := run("UTC0"); !strings.Contains(utc, "1980") {
		t.Errorf("TZ=UTC0: want \"1980\" in output, got %q", utc)
	}
	if est := run("EST5"); !strings.Contains(est, "1979") {
		t.Errorf("TZ=EST5: want \"1979\" in output (UTC midnight Jan 1 1980 is Dec 31 1979 EST), got %q", est)
	}
}

func TestLongHuman(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "two-k", strings.Repeat("x", 2048))
	out, _, code := runToolAt(t, dir, "-lh")
	if code != 0 || !strings.Contains(out, " 2.0K ") {
		t.Errorf("ls -lh = (%q, %d), want 2.0K size", out, code)
	}
}

func TestLongSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skipf("symlink creation needs privileges on windows")
	}
	dir := t.TempDir()
	write(t, dir, "target", "x")
	if err := os.Symlink("target", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	out, _, code := runToolAt(t, dir, "-l")
	if code != 0 || !strings.Contains(out, "link -> target") {
		t.Errorf("ls -l = (%q, %d), want link -> target", out, code)
	}
	if !strings.Contains(out, "\nl") && !strings.HasPrefix(out, "l") {
		// the symlink line must carry the 'l' type char
		if !regexp.MustCompile(`(?m)^l`).MatchString(out) {
			t.Errorf("ls -l = %q, want a line starting with 'l'", out)
		}
	}
}

func TestInode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skipf("inode numbers are a documented 0 fallback on windows")
	}
	dir := t.TempDir()
	write(t, dir, "f", "x")
	out, _, code := runToolAt(t, dir, "-i")
	if code != 0 {
		t.Fatalf("ls -i code = %d", code)
	}
	fields := strings.Fields(out)
	if len(fields) != 2 || fields[1] != "f" {
		t.Fatalf("ls -i = %q", out)
	}
	if n, err := strconv.ParseUint(fields[0], 10, 64); err != nil || n == 0 {
		t.Errorf("ls -i inode = %q, want nonzero number", fields[0])
	}
}

// entryFields runs ls with args against a single-file dir and returns
// the whitespace-split fields of the one entry line (the total line is
// discarded).
func entryFields(t *testing.T, dir string, args ...string) []string {
	t.Helper()
	out, _, code := runToolAt(t, dir, args...)
	if code != 0 {
		t.Fatalf("ls %v code = %d, out = %q", args, code, out)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("ls %v lines = %q", args, lines)
	}
	return strings.Fields(lines[1])
}

// TestLongOwnerGroupColumns pins -g/-o/-n/--author to their GNU
// meanings: -g omits the OWNER column (not the group, which it looks
// like at a glance), -o omits the group, -n renders both IDs
// numerically without hiding either column, and --author adds an
// owner-duplicate column right after owner.
func TestLongOwnerGroupColumns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner/group column semantics are POSIX uid/gid specific")
	}
	dir := t.TempDir()
	write(t, dir, "f", "hello")

	base := entryFields(t, dir, "-l")
	if len(base) != 9 {
		t.Fatalf("ls -l fields = %v, want 9 (mode nlink owner group size mon day time name)", base)
	}
	owner, group := base[2], base[3]

	g := entryFields(t, dir, "-g")
	if len(g) != 8 || g[2] != group {
		t.Fatalf("ls -g fields = %v, want owner column dropped and group %q kept", g, group)
	}

	o := entryFields(t, dir, "-o")
	if len(o) != 8 || o[2] != owner {
		t.Fatalf("ls -o fields = %v, want group column dropped and owner %q kept", o, owner)
	}

	both := entryFields(t, dir, "-g", "-o")
	if len(both) != 7 {
		t.Fatalf("ls -go fields = %v, want both owner and group columns dropped", both)
	}

	n := entryFields(t, dir, "-n")
	if len(n) != 9 {
		t.Fatalf("ls -n fields = %v, want 9 fields (numeric owner/group still both shown)", n)
	}
	if _, err := strconv.Atoi(n[2]); err != nil {
		t.Errorf("ls -n owner field = %q, want numeric uid", n[2])
	}
	if _, err := strconv.Atoi(n[3]); err != nil {
		t.Errorf("ls -n group field = %q, want numeric gid", n[3])
	}

	a := entryFields(t, dir, "-l", "--author")
	if len(a) != 10 || a[2] != owner || a[3] != owner {
		t.Fatalf("ls -l --author fields = %v, want an author column (%q) duplicating owner right after it", a, owner)
	}
}

func TestUutilsDisplayOptions(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "b.go", "b")
	write(t, dir, "a.txt", "a")
	write(t, dir, "skip~", "x")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	out, _, code := runToolAt(t, dir, "--ignore=*.go", "--ignore-backups", "--file-type")
	if code != 0 || out != "a.txt\nsub/\n" {
		t.Fatalf("ls ignore/file-type = (%q, %d)", out, code)
	}
	out, _, code = runToolAt(t, dir, "--zero", "--sort=extension")
	if code != 0 || out != "skip~\x00sub\x00b.go\x00a.txt\x00" {
		t.Fatalf("ls --zero --sort=extension = (%q, %d)", out, code)
	}
	out, _, code = runToolAt(t, dir, "--format=commas")
	// The comma stream has no separator after the final entry.
	if code != 0 || out != "a.txt, b.go, skip~, sub\n" {
		t.Fatalf("ls --format=commas = (%q, %d)", out, code)
	}
}

func TestUutilsLongAliases(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "f", "hello")
	out, _, code := runToolAt(t, dir, "--long", "--no-group", "--quote-name")
	if code != 0 {
		t.Fatalf("ls aliases code = %d output=%q", code, out)
	}
	if !strings.Contains(out, `"f"`) {
		t.Fatalf("ls --quote-name output = %q", out)
	}
	if strings.Count(strings.Fields(strings.Split(strings.TrimSpace(out), "\n")[1])[0], "-") == 0 {
		t.Fatalf("ls --long output does not look long: %q", out)
	}
}

func TestUutilsRemainingLsFlags(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "v10", "x")
	write(t, dir, "v2", "x")
	out, _, code := runToolAt(t, dir, "-v")
	if code != 0 || out != "v2\nv10\n" {
		t.Fatalf("ls -v = (%q, %d)", out, code)
	}
	out, _, code = runToolAt(t, dir, "--size")
	if code != 0 {
		t.Fatalf("ls --size code = %d", code)
	}
	for _, name := range []string{"v2", "v10"} {
		if !strings.Contains(out, name) {
			t.Fatalf("ls --size output missing %s: %q", name, out)
		}
	}
	out, _, code = runToolAt(t, dir, "-V")
	if code != 0 || !strings.Contains(out, "ls (qiangli/coreutils)") {
		t.Fatalf("ls -V = (%q, %d)", out, code)
	}
}

func TestNonexistentOperand(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "real", "x")
	out, errb, code := runToolAt(t, dir, "nope", "real")
	if code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
	if !strings.Contains(errb, "cannot access 'nope'") {
		t.Errorf("stderr = %q", errb)
	}
	if !strings.Contains(out, "real") {
		t.Errorf("stdout = %q, want surviving operand listed", out)
	}
}

func TestUnknownFlag(t *testing.T) {
	_, errb, code := runTool(t, "--frobnicate")
	if code != 2 || !strings.Contains(errb, "frobnicate") || !strings.Contains(errb, "pure-Go") {
		t.Errorf("unknown flag: code=%d err=%q", code, errb)
	}
}

func TestHelpAndVersion(t *testing.T) {
	out, _, code := runTool(t, "--help")
	if code != 0 || !strings.Contains(out, "Usage: ls") {
		t.Errorf("--help: code=%d out=%q", code, out)
	}
	out, _, code = runTool(t, "--version")
	if code != 0 || !strings.Contains(out, "ls") {
		t.Errorf("--version: code=%d out=%q", code, out)
	}
}

func TestHumanSize(t *testing.T) {
	cases := []struct {
		n    uint64
		want string
	}{
		{0, "0"},
		{1023, "1023"},
		{1024, "1.0K"},
		{1025, "1.1K"},
		{2048, "2.0K"},
		{10 * 1024, "10K"},
		{1047552, "1023K"}, // 1023 * 1024
		{1048063, "1.0M"},  // ceils past 1023K into the next unit
		{1048576, "1.0M"},  // 1024K
		{1536 * 1024, "1.5M"},
	}
	for _, c := range cases {
		if got := humanSize(c.n); got != c.want {
			t.Errorf("humanSize(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestTimeWords(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "f", "x")
	atime := time.Date(2019, 5, 6, 7, 8, 9, 0, time.Local)
	mtime := time.Date(2020, 3, 4, 5, 6, 7, 0, time.Local)
	if err := os.Chtimes(p, atime, mtime); err != nil {
		t.Fatal(err)
	}

	// GNU ls accepts all four field families as --time words.
	words := []string{"atime", "access", "use", "ctime", "status", "mtime", "modification", "birth", "creation"}
	outs := map[string]string{}
	for _, w := range words {
		out, errb, code := runToolAt(t, dir, "-l", "--time="+w, "f")
		if code != 0 {
			t.Fatalf("ls -l --time=%s = (%q, %q, %d), want code 0", w, out, errb, code)
		}
		outs[w] = out
	}
	if _, errb, code := runToolAt(t, dir, "-l", "--time=bogus", "f"); code != 2 || !strings.Contains(errb, "--time=bogus") {
		t.Errorf("ls --time=bogus = (%q, %d), want exit 2 naming the word", errb, code)
	}

	// Synonyms select the same field: byte-identical output.
	for _, syn := range [][2]string{
		{"atime", "access"}, {"atime", "use"},
		{"ctime", "status"},
		{"mtime", "modification"},
		{"birth", "creation"},
	} {
		if outs[syn[0]] != outs[syn[1]] {
			t.Errorf("ls --time=%s = %q, want --time=%s output %q", syn[1], outs[syn[1]], syn[0], outs[syn[0]])
		}
	}

	// The field really is selected, never approximated by mtime.
	if !strings.Contains(outs["atime"], "2019") {
		t.Errorf("ls --time=atime = %q, want the 2019 access time", outs["atime"])
	}
	if !strings.Contains(outs["mtime"], "2020") {
		t.Errorf("ls --time=mtime = %q, want the 2020 modification time", outs["mtime"])
	}
	if defOut, _, _ := runToolAt(t, dir, "-l", "f"); defOut != outs["mtime"] {
		t.Errorf("ls -l = %q, want the --time=mtime output %q", defOut, outs["mtime"])
	}
	if runtime.GOOS == "windows" {
		// No POSIX status-change time on Windows; ctime maps to the last
		// write time (documented platform note in times_windows.go).
		if !strings.Contains(outs["ctime"], "2020") {
			t.Errorf("ls --time=ctime = %q, want the mtime mapping on windows", outs["ctime"])
		}
	} else if strings.Contains(outs["ctime"], "2019") || strings.Contains(outs["ctime"], "2020") {
		t.Errorf("ls --time=ctime = %q, want a status-change time distinct from atime/mtime", outs["ctime"])
	}

	// -u and -c are the short spellings of atime and ctime.
	if out, _, _ := runToolAt(t, dir, "-lu", "f"); out != outs["atime"] {
		t.Errorf("ls -lu = %q, want the --time=atime output %q", out, outs["atime"])
	}
	if out, _, _ := runToolAt(t, dir, "-lc", "f"); out != outs["ctime"] {
		t.Errorf("ls -lc = %q, want the --time=ctime output %q", out, outs["ctime"])
	}
	// -c/-u/--time all set one selector; the last occurrence wins (GNU).
	if out, _, _ := runToolAt(t, dir, "-l", "-u", "--time=ctime", "f"); out != outs["ctime"] {
		t.Errorf("ls -l -u --time=ctime = %q, want the ctime output %q", out, outs["ctime"])
	}
	if out, _, _ := runToolAt(t, dir, "-l", "--time=ctime", "-u", "f"); out != outs["atime"] {
		t.Errorf("ls -l --time=ctime -u = %q, want the atime output %q", out, outs["atime"])
	}
}

func TestTimeWordSorting(t *testing.T) {
	dir := t.TempDir()
	mt := time.Date(2022, 1, 1, 0, 0, 0, 0, time.Local)
	pa := write(t, dir, "aa", "x")
	pb := write(t, dir, "bb", "x")
	if err := os.Chtimes(pa, time.Date(2020, 1, 1, 0, 0, 0, 0, time.Local), mt); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(pb, time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local), mt); err != nil {
		t.Fatal(err)
	}

	// GNU: a non-mtime field with no explicit sort choice sorts the
	// short-format listing by that field, newest first...
	for _, args := range [][]string{{"--time=atime"}, {"-u"}} {
		if out, _, code := runToolAt(t, dir, args...); code != 0 || out != "bb\naa\n" {
			t.Errorf("ls %v = (%q, %d), want access-time order bb,aa", args, out, code)
		}
	}
	// ...an explicit sort choice wins...
	if out, _, code := runToolAt(t, dir, "--time=atime", "--sort=name"); code != 0 || out != "aa\nbb\n" {
		t.Errorf("ls --time=atime --sort=name = (%q, %d), want name order", out, code)
	}
	// ...and a long listing stays name-sorted while showing the field.
	out, _, code := runToolAt(t, dir, "-lu")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if code != 0 || len(lines) != 3 ||
		!strings.Contains(lines[1], "aa") || !strings.Contains(lines[1], "2020") ||
		!strings.Contains(lines[2], "bb") || !strings.Contains(lines[2], "2025") {
		t.Errorf("ls -lu = (%q, %d), want name order with access times shown", out, code)
	}
	// -lt with -u sorts by, and shows, the access time.
	out, _, code = runToolAt(t, dir, "-ltu")
	lines = strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if code != 0 || len(lines) != 3 ||
		!strings.Contains(lines[1], "bb") || !strings.Contains(lines[2], "aa") {
		t.Errorf("ls -ltu = (%q, %d), want access-time order bb,aa", out, code)
	}
}

// An empty symbolic link (POSIX allows one; pkg/emptylink stores it where
// the host refuses) is listed by -l with its empty contents and length 0.
func TestLsLongEmptySymlink(t *testing.T) {
	dir := t.TempDir()
	if err := emptylink.Symlink("", filepath.Join(dir, "emptysymlink")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	out, _, code := runToolAt(t, dir, "-l", "emptysymlink")
	out = strings.TrimRight(out, "\n")
	if code != 0 || !strings.HasSuffix(out, "emptysymlink -> ") {
		t.Fatalf("ls -l = (%q, %d), want a line ending in %q", out, code, "emptysymlink -> ")
	}
	if f := strings.Fields(out); len(f) < 5 || f[4] != "0" {
		t.Errorf("ls -l size field = %q, want 0", out)
	}
}
