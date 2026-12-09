package foldcmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func runFold(t *testing.T, input string, args ...string) (string, string, int) {
	t.Helper()
	var out, err bytes.Buffer
	rc := &tool.RunContext{
		Ctx: context.Background(), Dir: t.TempDir(), Env: []string{"LC_ALL=C.UTF-8"},
		Stdio: tool.Stdio{In: strings.NewReader(input), Out: &out, Err: &err},
	}
	code := run(rc, args)
	return out.String(), err.String(), code
}

func TestFoldWidthRunes(t *testing.T) {
	out, stderr, code := runFold(t, "abcdef\n", "-w", "3")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "abc\ndef\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldFirstWideUnitPreservesLeadingBreak(t *testing.T) {
	out, stderr, code := runFold(t, "\tCajkKP", "-w", "1")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "\n\t\nC\na\nj\nk\nK\nP"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldWideUnitAfterTextDoesNotAddEmptySegment(t *testing.T) {
	out, stderr, code := runFold(t, "a\t", "-w", "1")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "a\n\t"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldSpacesAndFile(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "in.txt")
	if err := os.WriteFile(name, []byte("alpha beta gamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Dir: dir, Stdio: tool.Stdio{Out: &out, Err: &stderr}}
	code := run(rc, []string{"-s", "-w", "10", "in.txt"})
	if code != 0 || stderr.String() != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
	// The blank after "beta" overflows column 10, so the break goes
	// after the last blank on the line — the one following "alpha" —
	// and that blank is kept (POSIX; verified against GNU/BSD fold).
	if want := "alpha \nbeta gamma\n"; out.String() != want {
		t.Fatalf("out=%q want %q", out.String(), want)
	}
}

func TestFoldSpacesKeepsTrailingBlank(t *testing.T) {
	// fold never deletes bytes: -s breaks after the blank, keeping it.
	out, stderr, code := runFold(t, "hello world\n", "-s", "-w", "8")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "hello \nworld\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldSpacesKeepsLeadingBlanks(t *testing.T) {
	// Continuation lines keep their leading blanks; nothing is trimmed.
	out, stderr, code := runFold(t, "aa   bb\n", "-s", "-w", "4")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "aa  \n bb\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldTabAdvancesColumn(t *testing.T) {
	// A tab advances to the next multiple of 8, so "a\tb" is 9 columns
	// and folds at width 8.
	out, stderr, code := runFold(t, "a\tb\n", "-w", "8")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "a\t\nb\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldBackspaceDecrementsColumn(t *testing.T) {
	out, stderr, code := runFold(t, "ab\bcd\n", "-w", "3")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	// Columns: a=1 b=2 \b=1 c=2 d=3 — all fit in one 3-column line.
	if want := "ab\bcd\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldBackspaceMovesOneColumnAfterWideRune(t *testing.T) {
	out, stderr, code := runFold(t, "界\bXX\n", "-w", "2")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "界\bX\nX\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldCarriageReturnResetsColumn(t *testing.T) {
	out, stderr, code := runFold(t, "abc\rdef\n", "-w", "4")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "abc\rdef\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldBytesCountsControlCharsAsOne(t *testing.T) {
	// With -b a tab is one byte like any other, so "a\tb" (3 bytes)
	// fits in width 3.
	out, stderr, code := runFold(t, "a\tb\n", "-b", "-w", "3")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "a\tb\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldBytesPreservesUtf8UnitsAtSmallWidth(t *testing.T) {
	out, stderr, code := runFold(t, "界界", "-w", "1", "-b")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "\n界\n界"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldBytesWideUnitAfterTextDoesNotAddEmptySegment(t *testing.T) {
	out, stderr, code := runFold(t, "a界", "-w", "1", "-b")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "a\n界"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldCharactersKeepsUTF8RunesWhole(t *testing.T) {
	out, stderr, code := runFold(t, "ééé\n", "-w", "2", "-c")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "éé\né\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldDefaultUsesDisplayColumns(t *testing.T) {
	out, stderr, code := runFold(t, "界界界\n", "-w", "3")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "界\n界\n界\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}

	out, stderr, code = runFold(t, "界界界\n", "-w", "3", "-c")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "界界界\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldCharactersTabStillAdvances(t *testing.T) {
	// -c counts characters, but per GNU a tab still advances to the
	// next multiple of 8 (only -b treats it as a single unit).
	out, stderr, code := runFold(t, "a\tb\n", "-c", "-w", "8")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "a\t\nb\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldBytesCountsUTF8EncodingWidth(t *testing.T) {
	out, stderr, code := runFold(t, "éé\n", "-w", "2", "-b")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "é\né\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldObsoleteWidthSyntax(t *testing.T) {
	out, stderr, code := runFold(t, "abcdef\n", "-3")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "abc\ndef\n"; out != want {
		t.Fatalf("out=%q want %q", out, want)
	}
}

func TestFoldPOSIXStopsOptionParsingAtFirstOperand(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"first":     "abc\n",
		"-w":        "def\n",
		"--width=1": "ghi\n",
		"-3":        "jkl\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"-w", "--width=1", "-3"} {
		var out, errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx: context.Background(), Dir: dir,
			Env:   []string{"LC_ALL=C", "POSIXLY_CORRECT="},
			Stdio: tool.Stdio{Out: &out, Err: &errb},
		}
		code := run(rc, []string{"first", name})
		want := "abc\n" + map[string]string{
			"-w": "def\n", "--width=1": "ghi\n", "-3": "jkl\n",
		}[name]
		if code != 0 || out.String() != want || errb.String() != "" {
			t.Errorf("fold first %s = (%q, %q, %d), want (%q, empty, 0)", name, out.String(), errb.String(), code, want)
		}
	}
}

func TestFoldGNUOptionsRemainInterspersed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "input"), []byte("abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	rc := &tool.RunContext{
		Ctx: context.Background(), Dir: dir, Env: []string{"LC_ALL=C"},
		Stdio: tool.Stdio{Out: &out, Err: &errb},
	}
	code := run(rc, []string{"input", "-3"})
	if code != 0 || out.String() != "abc\ndef\n" || errb.String() != "" {
		t.Fatalf("GNU interspersed obsolete width = (%q, %q, %d)", out.String(), errb.String(), code)
	}
}

func TestFoldRejectsBadWidth(t *testing.T) {
	_, stderr, code := runFold(t, "", "-w", "0")
	if code != 2 || !strings.Contains(stderr, "invalid number of columns") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestFoldPOSIXOperandsAndErrors(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	if err := os.WriteFile(first, []byte("abcd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("wxyz\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errb bytes.Buffer
	rc := &tool.RunContext{
		Ctx: context.Background(),
		Dir: dir,
		Stdio: tool.Stdio{
			In:  strings.NewReader("stdin\n"),
			Out: &out,
			Err: &errb,
		},
	}
	code := run(rc, []string{"-w", "2", "first", "-", "second"})
	if code != 0 || errb.String() != "" || out.String() != "ab\ncd\nst\ndi\nn\nwx\nyz\n" {
		t.Fatalf("fold files/stdin: code=%d out=%q err=%q", code, out.String(), errb.String())
	}

	out.Reset()
	errb.Reset()
	code = run(rc, []string{"missing", "first"})
	if code != 1 || !strings.Contains(errb.String(), "missing") || out.String() != "abcd\n" {
		t.Fatalf("fold missing then file: code=%d out=%q err=%q", code, out.String(), errb.String())
	}
}

func TestFoldClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var stderr bytes.Buffer
		rc := &tool.RunContext{Ctx: t.Context(), Dir: t.TempDir(), Env: []string{"LC_ALL=C"}, SIGPIPEIgnored: ignored,
			Stdio: tool.Stdio{In: strings.NewReader(strings.Repeat("match\n", 2048)), Out: tool.ClosedPipeWriter{}, Err: &stderr}}
		code := cmd.Run(rc, nil)
		if !ignored && (code != 0 || stderr.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, stderr.String())
		}
		if ignored && (code != 1 || !strings.HasPrefix(stderr.String(), "fold: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a write diagnostic", code, stderr.String())
		}
	}
}
