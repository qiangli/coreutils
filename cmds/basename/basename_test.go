package basenamecmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

// runTool is the canonical test harness shape for cmds packages.
func runTool(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	rc := &tool.RunContext{
		Ctx:   context.Background(),
		Dir:   t.TempDir(),
		Stdio: tool.Stdio{In: strings.NewReader(""), Out: &out, Err: &errb},
	}
	code = cmd.Run(rc, args)
	return out.String(), errb.String(), code
}

func TestBasename(t *testing.T) {
	cases := []struct {
		args []string
		want string
		code int
	}{
		{[]string{"/usr/bin/sort"}, "sort\n", 0},
		{[]string{"include/stdio.h", ".h"}, "stdio\n", 0},
		{[]string{"-s", ".h", "include/stdio.h"}, "stdio\n", 0},
		{[]string{"-a", "any/str1", "any/str2"}, "str1\nstr2\n", 0},
		// An empty suffix is still an explicit -s, which implies -a.
		{[]string{"-s", "", "any/str1", "any/str2"}, "str1\nstr2\n", 0},
		{[]string{"--suffix", "", "any/str1", "any/str2"}, "str1\nstr2\n", 0},
		{[]string{"--suffix=", "any/str1", "any/str2"}, "str1\nstr2\n", 0},
		{[]string{"/usr/lib/"}, "lib\n", 0},
		{[]string{"/"}, "/\n", 0},
		{[]string{"////"}, "/\n", 0},
		{[]string{"//"}, "/\n", 0}, // permitted implementation-defined choice
		{[]string{""}, "\n", 0},    // permitted unspecified empty-string choice
		{[]string{"name", ".x"}, "name\n", 0},
		{[]string{"-a", "a", "b", "c"}, "a\nb\nc\n", 0},
		{[]string{"-z", "a/b"}, "b\x00", 0},
		// Options must precede operands; after NAME, --zero is the suffix.
		{[]string{"a", "--zero"}, "a\n", 0},
		// suffix equal to the whole name is NOT removed (GNU rule)
		{[]string{".h", ".h"}, ".h\n", 0},
	}
	for _, c := range cases {
		out, _, code := runTool(t, c.args...)
		if out != c.want || code != c.code {
			t.Errorf("basename %v = (%q, %d), want (%q, %d)", c.args, out, code, c.want, c.code)
		}
	}
}

// TestBasenameEndOfOptions pins the "--" Utility Syntax Guideline 10
// special token: after "--", an option-like first operand is taken
// literally as the string operand rather than parsed as a flag. POSIX
// basename defines no options, so this is the sole documented special
// token and is the only way to name a string beginning with '-'.
func TestBasenameEndOfOptions(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--", "-a"}, "-a\n"},
		{[]string{"--", "--zero"}, "--zero\n"},
		{[]string{"--", "-s"}, "-s\n"},
		// "--" then the classic two-operand form: option-like string with a suffix.
		{[]string{"--", "/tmp/-x.h", ".h"}, "-x\n"},
	}
	for _, c := range cases {
		out, errb, code := runTool(t, c.args...)
		if out != c.want || code != 0 || errb != "" {
			t.Errorf("basename %v = (%q, %q, %d), want (%q, 0)", c.args, out, errb, code, c.want)
		}
	}
}

// TestBasenameByteSafety pins that component splitting is bytewise on '/'
// (0x2F), which can never be a byte of a multi-byte character in a
// POSIX-conformant encoding, so the result is independent of LC_CTYPE and
// non-ASCII bytes are preserved verbatim.
func TestBasenameByteSafety(t *testing.T) {
	cases := []struct {
		arg  string
		want string
	}{
		{"/日本/語", "語\n"},
		{"café/x", "x\n"},
		{"日本語", "日本語\n"},
		{"/日本/", "日本\n"},
		{"/\xff/\xfe", "\xfe\n"},
	}
	for _, c := range cases {
		out, errb, code := runTool(t, c.arg)
		if out != c.want || code != 0 || errb != "" {
			t.Errorf("basename %q = (%q, %q, %d), want (%q, 0)", c.arg, out, errb, code, c.want)
		}
	}
}

// panicReader fails the test if standard input is ever read: POSIX
// basename does not use stdin.
type panicReader struct{ t *testing.T }

func (r panicReader) Read([]byte) (int, error) {
	r.t.Helper()
	r.t.Fatal("basename must not read standard input")
	return 0, io.EOF
}

// TestBasenameDoesNotConsumeStdin pins the STDIN clause ("Not used.")
// across a successful run and an error run.
func TestBasenameDoesNotConsumeStdin(t *testing.T) {
	tests := []struct {
		args     []string
		wantCode int
	}{
		{[]string{"a/b"}, 0},
		{[]string{}, 2},
		{[]string{"a", "b", "c"}, 2},
	}
	for _, tc := range tests {
		var out, errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:   context.Background(),
			Dir:   t.TempDir(),
			Stdio: tool.Stdio{In: panicReader{t}, Out: &out, Err: &errb},
		}
		if code := cmd.Run(rc, tc.args); code != tc.wantCode {
			t.Errorf("basename %v: code=%d, want %d", tc.args, code, tc.wantCode)
		}
	}
}

func TestBasenameErrors(t *testing.T) {
	_, errb, code := runTool(t)
	if code != 2 || !strings.Contains(errb, "missing operand") {
		t.Errorf("no args: code=%d err=%q", code, errb)
	}
	// Unknown flag: contract error, exit 2, names the flag.
	_, errb, code = runTool(t, "--frobnicate", "x")
	if code != 2 || !strings.Contains(errb, "frobnicate") || !strings.Contains(errb, "pure-Go") {
		t.Errorf("unknown flag: code=%d err=%q", code, errb)
	}
	_, errb, code = runTool(t, "a", "b", "c")
	if code != 2 || !strings.Contains(errb, "extra operand") {
		t.Errorf("3 args: code=%d err=%q", code, errb)
	}
}

type failingWriter struct {
	n   int
	err error
}

func (w failingWriter) Write(p []byte) (int, error) {
	if w.n > len(p) {
		return len(p), w.err
	}
	return w.n, w.err
}

type failAfterWriter struct {
	okWrites int
	err      error
}

func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.okWrites > 0 {
		w.okWrites--
		return len(p), nil
	}
	return 0, w.err
}

func TestBasenameWriteErrors(t *testing.T) {
	tests := []struct {
		name string
		out  io.Writer
	}{
		{"error", failingWriter{err: errors.New("output unavailable")}},
		{"short write", failingWriter{n: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var errb bytes.Buffer
			rc := &tool.RunContext{
				Ctx:   context.Background(),
				Dir:   t.TempDir(),
				Stdio: tool.Stdio{In: strings.NewReader(""), Out: tc.out, Err: &errb},
			}
			if code := cmd.Run(rc, []string{"a/b"}); code != 1 {
				t.Errorf("write failure: code=%d, want 1", code)
			}
			if !strings.Contains(errb.String(), "basename: write error:") {
				t.Errorf("write failure: stderr=%q, want diagnostic", errb.String())
			}
		})
	}
}

func TestBasenameWriteErrorAfterMultipleOutput(t *testing.T) {
	var errb bytes.Buffer
	rc := &tool.RunContext{
		Ctx: context.Background(),
		Dir: t.TempDir(),
		Stdio: tool.Stdio{
			In:  strings.NewReader(""),
			Out: &failAfterWriter{okWrites: 1, err: errors.New("output unavailable")},
			Err: &errb,
		},
	}
	if code := cmd.Run(rc, []string{"-a", "a/b", "c/d"}); code != 1 {
		t.Errorf("write failure after partial output: code=%d, want 1", code)
	}
	if !strings.Contains(errb.String(), "basename: write error:") {
		t.Errorf("write failure after partial output: stderr=%q, want diagnostic", errb.String())
	}
}

func TestHelpAndVersion(t *testing.T) {
	out, _, code := runTool(t, "--help")
	if code != 0 || !strings.Contains(out, "Usage: basename") {
		t.Errorf("--help: code=%d out=%q", code, out)
	}
	for _, flag := range []string{"-h, --help", "-V, --version"} {
		if !strings.Contains(out, flag) {
			t.Errorf("--help output missing %q:\n%s", flag, out)
		}
	}
	out, _, code = runTool(t, "-h")
	if code != 0 || !strings.Contains(out, "Usage: basename") {
		t.Errorf("-h: code=%d out=%q", code, out)
	}
	out, _, code = runTool(t, "--version")
	if code != 0 || !strings.Contains(out, "basename") {
		t.Errorf("--version: code=%d out=%q", code, out)
	}
	out, _, code = runTool(t, "-V")
	if code != 0 || !strings.Contains(out, "basename") {
		t.Errorf("-V: code=%d out=%q", code, out)
	}
	out, _, code = runTool(t, "-azV", "a/b")
	if code != 0 || !strings.Contains(out, "basename") {
		t.Errorf("-azV: code=%d out=%q", code, out)
	}
}

func TestBasenameClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:            context.Background(),
			SIGPIPEIgnored: ignored,
			Stdio:          tool.Stdio{Out: tool.ClosedPipeWriter{}, Err: &errb},
		}
		code := cmd.Run(rc, []string{"dir/file"})
		if !ignored && (code != 0 || errb.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errb.String())
		}
		if ignored && (code != 1 || !strings.Contains(errb.String(), "basename: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
