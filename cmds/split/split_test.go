package splitcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func runTool(t *testing.T, dir, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	var out, errb bytes.Buffer
	rc := &tool.RunContext{
		Ctx:   context.Background(),
		Dir:   dir,
		Stdio: tool.Stdio{In: strings.NewReader(stdin), Out: &out, Err: &errb},
	}
	code = cmd.Run(rc, args)
	return out.String(), errb.String(), code
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSplitLines(t *testing.T) {
	dir := t.TempDir()
	_, _, code := runTool(t, dir, "1\n2\n3\n", "-l", "1")
	if code != 0 {
		t.Fatalf("split -l 1: code=%d", code)
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa", "xab", "xac"}) {
		t.Fatalf("files: %v", got)
	}
	if readFile(t, dir, "xaa") != "1\n" || readFile(t, dir, "xab") != "2\n" || readFile(t, dir, "xac") != "3\n" {
		t.Error("wrong contents")
	}
}

func TestSplitObsoleteShorthand(t *testing.T) {
	dir := t.TempDir()
	_, _, code := runTool(t, dir, "1\n2\n3\n", "-2")
	if code != 0 {
		t.Fatalf("split -2: code=%d", code)
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa", "xab"}) {
		t.Fatalf("files: %v", got)
	}
	if readFile(t, dir, "xaa") != "1\n2\n" || readFile(t, dir, "xab") != "3\n" {
		t.Error("wrong contents")
	}
}

func TestSplitBytes(t *testing.T) {
	dir := t.TempDir()
	_, _, code := runTool(t, dir, "abcdefghij", "-b", "4")
	if code != 0 {
		t.Fatalf("split -b 4: code=%d", code)
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa", "xab", "xac"}) {
		t.Fatalf("files: %v", got)
	}
	if readFile(t, dir, "xaa") != "abcd" || readFile(t, dir, "xab") != "efgh" || readFile(t, dir, "xac") != "ij" {
		t.Error("wrong contents")
	}

	// SIZE suffixes are accepted.
	dir2 := t.TempDir()
	if _, _, code := runTool(t, dir2, "small", "-b", "1K"); code != 0 {
		t.Fatalf("split -b 1K: code=%d", code)
	}
	if got := listFiles(t, dir2); !equal(got, []string{"xaa"}) {
		t.Fatalf("files: %v", got)
	}
}

func TestSplitNumericAndSuffixLen(t *testing.T) {
	dir := t.TempDir()
	if _, _, code := runTool(t, dir, "1\n2\n", "-d", "-l", "1"); code != 0 {
		t.Fatal("split -d failed")
	}
	if got := listFiles(t, dir); !equal(got, []string{"x00", "x01"}) {
		t.Fatalf("numeric suffixes: %v", got)
	}

	dir2 := t.TempDir()
	if _, _, code := runTool(t, dir2, "1\n2\n", "-a", "1", "-l", "1"); code != 0 {
		t.Fatal("split -a 1 failed")
	}
	if got := listFiles(t, dir2); !equal(got, []string{"xa", "xb"}) {
		t.Fatalf("-a 1 suffixes: %v", got)
	}
}

func TestSplitSuffixExhaustion(t *testing.T) {
	dir := t.TempDir()
	// 11 pieces with fixed numeric width 1 -> only 10 names exist.
	input := strings.Repeat("l\n", 11)
	_, errb, code := runTool(t, dir, input, "-d", "-a", "1", "-l", "1")
	if code != 1 || !strings.Contains(errb, "output file suffixes exhausted") {
		t.Errorf("exhaustion: err=%q code=%d", errb, code)
	}
}

func TestSplitSuffixLengthMustBePositive(t *testing.T) {
	dir := t.TempDir()
	_, errb, code := runTool(t, dir, "line\n", "-a", "0", "-l", "1")
	if code == 0 || !strings.Contains(errb, "invalid suffix length") {
		t.Fatalf("split -a 0 = (stderr %q, code %d), want usage failure", errb, code)
	}
	if files := listFiles(t, dir); len(files) != 0 {
		t.Fatalf("split -a 0 created output before validation: %v", files)
	}
}

func TestSplitAutoWiden(t *testing.T) {
	dir := t.TempDir()
	// 91 pieces, numeric, auto width: x00..x89 then x9000 (GNU
	// reserved-last-symbol scheme).
	var b strings.Builder
	for i := 0; i < 91; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	if _, _, code := runTool(t, dir, b.String(), "-d", "-l", "1"); code != 0 {
		t.Fatal("split auto-widen failed")
	}
	got := listFiles(t, dir)
	if len(got) != 91 || got[0] != "x00" || got[89] != "x89" || got[90] != "x9000" {
		t.Errorf("auto-widen names: n=%d first=%s last=%s", len(got), got[0], got[len(got)-1])
	}
}

func TestSplitPOSIXDefaultSuffixExhaustion(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 677; i++ {
		input.WriteString("x\n")
	}
	for _, env := range []string{"POSIXLY_CORRECT=1", "POSIXLY_CORRECT="} {
		t.Run(env, func(t *testing.T) {
			dir := t.TempDir()
			var out, errb bytes.Buffer
			rc := &tool.RunContext{
				Ctx: context.Background(), Dir: dir, Env: []string{env},
				Stdio: tool.Stdio{In: strings.NewReader(input.String()), Out: &out, Err: &errb},
			}
			if code := run(rc, []string{"-l", "1"}); code != 1 {
				t.Fatalf("exit %d, want 1 after the 676 two-letter suffixes", code)
			}
			if !strings.Contains(errb.String(), "suffixes exhausted") {
				t.Fatalf("stderr %q does not report suffix exhaustion", errb.String())
			}
			files := listFiles(t, dir)
			if len(files) != 676 || files[0] != "xaa" || files[len(files)-1] != "xzz" {
				t.Fatalf("POSIX suffix namespace: count=%d first=%q last=%q", len(files), files[0], files[len(files)-1])
			}
		})
	}
}

func TestSplitChunks(t *testing.T) {
	dir := t.TempDir()
	if _, _, code := runTool(t, dir, "abcdefghij", "-n", "3"); code != 0 {
		t.Fatal("split -n 3 failed")
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa", "xab", "xac"}) {
		t.Fatalf("files: %v", got)
	}
	if readFile(t, dir, "xaa") != "abcd" || readFile(t, dir, "xab") != "efg" || readFile(t, dir, "xac") != "hij" {
		t.Errorf("wrong chunk contents: %q %q %q", readFile(t, dir, "xaa"), readFile(t, dir, "xab"), readFile(t, dir, "xac"))
	}

	// l/N keeps lines intact.
	dir2 := t.TempDir()
	if _, _, code := runTool(t, dir2, "aaaa\nbb\ncc\n", "-n", "l/2"); code != 0 {
		t.Fatal("split -n l/2 failed")
	}
	whole := ""
	for _, name := range listFiles(t, dir2) {
		content := readFile(t, dir2, name)
		whole += content
		if content != "" && !strings.HasSuffix(content, "\n") {
			t.Errorf("chunk %s splits a line: %q", name, content)
		}
	}
	if whole != "aaaa\nbb\ncc\n" {
		t.Errorf("l/2 lost data: %q", whole)
	}

	// l/2 honors --separator when splitting by lines.
	dir2b := t.TempDir()
	if _, _, code := runTool(t, dir2b, "aa:bb:cc", "-n", "l/2", "-t", ":"); code != 0 {
		t.Fatal("split -n l/2 -t: failed")
	}
	got := listFiles(t, dir2b)
	if len(got) != 2 {
		t.Fatalf("-n l/2 -t wrong file count: %v", got)
	}
	if got[0] != "xaa" || got[1] != "xab" {
		t.Fatalf("-n l/2 -t files: %v", got)
	}
	var merged strings.Builder
	for _, name := range got {
		c := readFile(t, dir2b, name)
		merged.WriteString(c)
		if name != got[len(got)-1] && !strings.HasSuffix(c, ":") {
			t.Errorf("-n l/2 -t split inside separator in %s: %q", name, c)
		}
	}
	if merged.String() != "aa:bb:cc" {
		t.Errorf("-n l/2 -t merged wrong: %q", merged.String())
	}

	// --elide-empty-files suppresses empty files for line-chunks.
	dir2c := t.TempDir()
	if _, _, code := runTool(t, dir2c, "x\n", "-n", "l/3", "-e"); code != 0 {
		t.Fatal("split -n l/3 -e failed")
	}
	got2c := listFiles(t, dir2c)
	if len(got2c) != 1 || got2c[0] != "xaa" {
		t.Fatalf("-n l/3 -e files: %v", got2c)
	}
	if readFile(t, dir2c, "xaa") != "x\n" {
		t.Errorf("-n l/3 -e wrong contents: %q", readFile(t, dir2c, "xaa"))
	}

	// Unsupported chunk forms fail loudly.
	_, errb, code := runTool(t, "", "x", "-n", "z/4")
	if code != 2 || !strings.Contains(errb, "not supported") {
		t.Errorf("-n z/4: err=%q code=%d", errb, code)
	}
}

func TestSplitChunksRejectsUnboundedNamedDevice(t *testing.T) {
	if _, err := os.Stat("/dev/zero"); err != nil {
		t.Skip("/dev/zero is unavailable")
	}

	originalRead := readChunkInput
	materialized := false
	readChunkInput = func(io.Reader) ([]byte, error) {
		materialized = true
		return nil, errors.New("unexpected materialization")
	}
	t.Cleanup(func() { readChunkInput = originalRead })

	dir := t.TempDir()
	_, errb, code := runTool(t, dir, "", "-n", "2", "/dev/zero")
	if code != 1 || errb != "split: /dev/zero: cannot determine file size\n" {
		t.Fatalf("split -n /dev/zero: code=%d stderr=%q", code, errb)
	}
	if materialized {
		t.Fatal("split materialized an input whose size cannot be determined")
	}
	if got := listFiles(t, dir); len(got) != 0 {
		t.Fatalf("split created output files for rejected input: %v", got)
	}
}

func TestSplitChunksAllowsNullDevice(t *testing.T) {
	if _, err := os.Stat(os.DevNull); err != nil {
		t.Skip("null device is unavailable")
	}

	dir := t.TempDir()
	_, errb, code := runTool(t, dir, "", "-n", "2", os.DevNull)
	if code != 0 {
		t.Fatalf("split -n null device: code=%d stderr=%q", code, errb)
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa", "xab"}) {
		t.Fatalf("null-device outputs: %v", got)
	}
}

func TestSplitOperandsAndPrefix(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "in.txt"), []byte("1\n2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, code := runTool(t, dir, "", "-l", "1", "in.txt", "part_"); code != 0 {
		t.Fatal("split with prefix failed")
	}
	got := listFiles(t, dir)
	if !equal(got, []string{"in.txt", "part_aa", "part_ab"}) {
		t.Fatalf("files: %v", got)
	}

	_, errb, code := runTool(t, "", "", "a", "b", "c")
	if code != 2 || !strings.Contains(errb, "extra operand") {
		t.Errorf("extra operand: err=%q code=%d", errb, code)
	}
}

func TestSplitErrors(t *testing.T) {
	_, errb, code := runTool(t, "", "", "-l", "0")
	if code != 2 || !strings.Contains(errb, "invalid number of lines") {
		t.Errorf("-l 0: err=%q code=%d", errb, code)
	}

	_, errb, code = runTool(t, "", "", "-b", "x")
	if code != 2 || !strings.Contains(errb, "invalid number of bytes") {
		t.Errorf("-b x: err=%q code=%d", errb, code)
	}

	_, errb, code = runTool(t, "", "", "-l", "1", "-b", "2")
	if code != 2 || !strings.Contains(errb, "cannot split in more than one way") {
		t.Errorf("two modes: err=%q code=%d", errb, code)
	}

	_, errb, code = runTool(t, "", "", "missing")
	if code != 1 || !strings.Contains(errb, "cannot open 'missing' for reading") {
		t.Errorf("missing file: err=%q code=%d", errb, code)
	}

	_, errb, code = runTool(t, "", "", "--numeric-suffixes=5")
	if code != 2 || !strings.Contains(errb, "not supported") {
		t.Errorf("numeric-suffixes=5: err=%q code=%d", errb, code)
	}

	_, errb, code = runTool(t, "", "", "--frobnicate")
	if code != 2 || !strings.Contains(errb, "frobnicate") || !strings.Contains(errb, "pure-Go") {
		t.Errorf("unknown flag: err=%q code=%d", errb, code)
	}
}

func TestSplitHelpVersion(t *testing.T) {
	out, _, code := runTool(t, "", "", "--help")
	if code != 0 || !strings.Contains(out, "Usage: split") {
		t.Errorf("--help: code=%d out=%q", code, out)
	}
	out, _, code = runTool(t, "", "", "--version")
	if code != 0 || !strings.Contains(out, "split") {
		t.Errorf("--version: code=%d out=%q", code, out)
	}
}

func TestSplitNewFlags(t *testing.T) {
	// --additional-suffix
	dir := t.TempDir()
	_, _, code := runTool(t, dir, "1\n2\n", "-l", "1", "--additional-suffix", ".txt")
	if code != 0 {
		t.Fatalf("--additional-suffix: code=%d", code)
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa.txt", "xab.txt"}) {
		t.Fatalf("--additional-suffix files: %v", got)
	}

	// --hex-suffixes
	dir2 := t.TempDir()
	_, _, code = runTool(t, dir2, "1\n2\n3\n", "-l", "1", "--hex-suffixes")
	if code != 0 {
		t.Fatalf("--hex-suffixes: code=%d", code)
	}
	got2 := listFiles(t, dir2)
	if len(got2) != 3 || got2[0] != "x00" || got2[1] != "x01" || got2[2] != "x02" {
		t.Fatalf("--hex-suffixes files: %v", got2)
	}

	// -x shorthand for hex suffixes
	dir2b := t.TempDir()
	_, _, code = runTool(t, dir2b, "1\n2\n", "-l", "1", "-x")
	if code != 0 {
		t.Fatalf("split -x: code=%d", code)
	}
	got2b := listFiles(t, dir2b)
	if len(got2b) != 2 || got2b[0] != "x00" || got2b[1] != "x01" {
		t.Fatalf("-x files: %v", got2b)
	}

	// -x and -d are mutually exclusive
	_, errb, code := runTool(t, "", "", "-x", "-d")
	if code != 2 || !strings.Contains(errb, "cannot combine -x with --numeric-suffixes") {
		t.Fatalf("-x with -d: code=%d err=%q", code, errb)
	}

	// --filter is unsupported
	_, errb, code = runTool(t, "", "", "--filter", "cat >/dev/null")
	if code != 2 || !strings.Contains(errb, "not supported") {
		t.Fatalf("--filter: code=%d err=%q", code, errb)
	}

	// --elide-empty-files -e with -n
	dir3 := t.TempDir()
	_, _, code = runTool(t, dir3, "ab", "-n", "3", "-e")
	if code != 0 {
		t.Fatalf("-n 3 -e: code=%d", code)
	}
	got3 := listFiles(t, dir3)
	if len(got3) == 3 {
		t.Errorf("-e should elide empty files, got %v", got3)
	}

	// --separator / -t
	dir4 := t.TempDir()
	_, _, code = runTool(t, dir4, "a:b:c:d:", "-l", "2", "-t", ":")
	if code != 0 {
		t.Fatalf("--separator: code=%d", code)
	}
	if got := listFiles(t, dir4); !equal(got, []string{"xaa", "xab"}) {
		t.Fatalf("--separator files: %v", got)
	}
	if readFile(t, dir4, "xaa") != "a:b:" || readFile(t, dir4, "xab") != "c:d:" {
		t.Error("--separator wrong contents")
	}

	// --verbose
	dir5 := t.TempDir()
	_, errb, code = runTool(t, dir5, "1\n", "-l", "1", "--verbose")
	if code != 0 {
		t.Fatalf("--verbose: code=%d", code)
	}
	if !strings.Contains(errb, "xaa") {
		t.Errorf("--verbose should print file names, got: %q", errb)
	}

	// --line-bytes / -C
	dir6 := t.TempDir()
	_, _, code = runTool(t, dir6, "hello\nworld\na\n", "-C", "6")
	if code != 0 {
		t.Fatalf("-C: code=%d", code)
	}
	got6 := listFiles(t, dir6)
	if len(got6) < 2 {
		t.Fatalf("-C files: %v", got6)
	}
	// Content should preserve lines
	for _, name := range got6 {
		c := readFile(t, dir6, name)
		if len(c) > 7 { // 6 bytes + possible newline
			t.Errorf("-C line too long in %s: %q", name, c)
		}
	}
}

func TestSplitRoundRobin(t *testing.T) {
	// 7 lines distributed round-robin across 3 files.
	dir := t.TempDir()
	_, errb, code := runTool(t, dir, "1\n2\n3\n4\n5\n6\n7\n", "-n", "r/3")
	if code != 0 {
		t.Fatalf("split -n r/3: code=%d stderr=%q", code, errb)
	}
	if got := listFiles(t, dir); !equal(got, []string{"xaa", "xab", "xac"}) {
		t.Fatalf("files: %v", got)
	}
	for name, want := range map[string]string{
		"xaa": "1\n4\n7\n",
		"xab": "2\n5\n",
		"xac": "3\n6\n",
	} {
		if got := readFile(t, dir, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	// Fewer lines than N without -e: empty third file created.
	dir2 := t.TempDir()
	_, errb, code = runTool(t, dir2, "a\nb\n", "-n", "r/3")
	if code != 0 {
		t.Fatalf("split -n r/3 short: code=%d stderr=%q", code, errb)
	}
	if got := listFiles(t, dir2); !equal(got, []string{"xaa", "xab", "xac"}) {
		t.Fatalf("short files without -e: %v", got)
	}
	if got := readFile(t, dir2, "xac"); got != "" {
		t.Fatalf("xac = %q, want empty", got)
	}

	// Fewer lines than N with -e: empty third file elided.
	dir3 := t.TempDir()
	_, errb, code = runTool(t, dir3, "a\nb\n", "-e", "-n", "r/3")
	if code != 0 {
		t.Fatalf("split -e -n r/3 short: code=%d stderr=%q", code, errb)
	}
	if got := listFiles(t, dir3); !equal(got, []string{"xaa", "xab"}) {
		t.Fatalf("short files with -e: %v", got)
	}

	// Custom separator -t :
	dir4 := t.TempDir()
	_, errb, code = runTool(t, dir4, "a:b:c:d:", "-t", ":", "-n", "r/2")
	if code != 0 {
		t.Fatalf("split -t : -n r/2: code=%d stderr=%q", code, errb)
	}
	if got := readFile(t, dir4, "xaa"); got != "a:c:" {
		t.Errorf("xaa = %q, want %q", got, "a:c:")
	}
	if got := readFile(t, dir4, "xab"); got != "b:d:" {
		t.Errorf("xab = %q, want %q", got, "b:d:")
	}

	// Invalid r/0 rejected with usage error.
	if _, _, code := runTool(t, "", "a\n", "-n", "r/0"); code != 2 {
		t.Fatalf("split -n r/0: code=%d, want 2", code)
	}

	// K/N, l/K/N, r/K/N write the K-th chunk to stdout (no files created),
	// matching GNU split.
	const sample = "1\n2\n3\n4\n5\n6\n7\n"
	for _, tc := range []struct {
		spec string
		want string
	}{
		{"1/3", "1\n2\n3"},
		{"2/3", "\n4\n5\n"},
		{"3/3", "6\n7\n"},
		{"l/1/3", "1\n2\n3\n"},
		{"l/2/3", "4\n5\n"},
		{"l/3/3", "6\n7\n"},
		{"r/1/3", "1\n4\n7\n"},
		{"r/2/3", "2\n5\n"},
		{"r/3/3", "3\n6\n"},
	} {
		outDir := t.TempDir()
		stdout, stderr, code := runTool(t, outDir, sample, "-n", tc.spec)
		if code != 0 || stdout != tc.want {
			t.Errorf("split -n %s: got (code=%d stdout=%q stderr=%q), want %q", tc.spec, code, stdout, stderr, tc.want)
		}
		if files := listFiles(t, outDir); len(files) != 0 {
			t.Errorf("split -n %s created files %v, want none", tc.spec, files)
		}
	}
	for _, bad := range []string{"0/3", "4/3", "l/0/3", "r/4/3"} {
		if _, _, code := runTool(t, "", sample, "-n", bad); code != 2 {
			t.Errorf("split -n %s: code=%d, want 2", bad, code)
		}
	}
}

func TestSplitGNUGapsA7D3C91E(t *testing.T) {
	// -u / --unbuffered with -n r/N accepted and produces identical output.
	dir := t.TempDir()
	_, errb, code := runTool(t, dir, "1\n2\n3\n4\n", "-u", "-n", "r/2")
	if code != 0 {
		t.Fatalf("split -u -n r/2: code=%d stderr=%q", code, errb)
	}
	if readFile(t, dir, "xaa") != "1\n3\n" || readFile(t, dir, "xab") != "2\n4\n" {
		t.Fatalf("split -u -n r/2 wrong output: %q / %q", readFile(t, dir, "xaa"), readFile(t, dir, "xab"))
	}

	// -n r/N on a FIFO/pipe (no known stat size) succeeds without "cannot determine file size".
	if mkfifoBin, err := exec.LookPath("mkfifo"); err == nil {
		dirPipe := t.TempDir()
		fifo := filepath.Join(dirPipe, "p.fifo")
		if err := exec.Command(mkfifoBin, fifo).Run(); err == nil {
			go func() {
				f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
				if err == nil {
					_, _ = f.WriteString("a\nb\nc\nd\n")
					_ = f.Close()
				}
			}()
			_, errb, code := runTool(t, dirPipe, "", "-n", "r/2", fifo)
			if code != 0 {
				t.Fatalf("split -n r/2 fifo: code=%d stderr=%q", code, errb)
			}
			if readFile(t, dirPipe, "xaa") != "a\nc\n" || readFile(t, dirPipe, "xab") != "b\nd\n" {
				t.Fatalf("fifo output wrong: %q / %q", readFile(t, dirPipe, "xaa"), readFile(t, dirPipe, "xab"))
			}
		}
	}

	// -x writes x00, x01 (2-char default width), matching GNU split.
	dirHex := t.TempDir()
	_, errb, code = runTool(t, dirHex, "a\nb\n", "-x", "-l", "1")
	if code != 0 {
		t.Fatalf("split -x -l 1: code=%d stderr=%q", code, errb)
	}
	if got := listFiles(t, dirHex); !equal(got, []string{"x00", "x01"}) {
		t.Fatalf("-x files = %v, want [x00 x01]", got)
	}

	// -n 700 widens every suffix to 3 letters upfront (xaaa .. xbaz), matching GNU split.
	dirWide := t.TempDir()
	data := strings.Repeat("a", 700)
	_, errb, code = runTool(t, dirWide, data, "-n", "700")
	if code != 0 {
		t.Fatalf("split -n 700: code=%d stderr=%q", code, errb)
	}
	files := listFiles(t, dirWide)
	if len(files) != 700 || files[0] != "xaaa" || files[699] != "xbax" {
		t.Fatalf("-n 700 files: len=%d first=%q last=%q, want 700 xaaa..xbax", len(files), files[0], files[len(files)-1])
	}

	// -e -n l/9 on 7 lines skips empty middle chunks without consuming suffixes (xaa..xag).
	dirElide := t.TempDir()
	_, errb, code = runTool(t, dirElide, "1\n2\n3\n4\n5\n6\n7\n", "-e", "-n", "l/9")
	if code != 0 {
		t.Fatalf("split -e -n l/9: code=%d stderr=%q", code, errb)
	}
	wantElide := []string{"xaa", "xab", "xac", "xad", "xae", "xaf", "xag"}
	if got := listFiles(t, dirElide); !equal(got, wantElide) {
		t.Fatalf("-e -n l/9 files = %v, want %v", got, wantElide)
	}
	for i, name := range wantElide {
		want := fmt.Sprintf("%d\n", i+1)
		if got := readFile(t, dirElide, name); got != want {
			t.Errorf("-e -n l/9 %s = %q, want %q", name, got, want)
		}
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
