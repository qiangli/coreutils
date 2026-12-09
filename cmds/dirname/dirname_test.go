package dirnamecmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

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

func TestDirname(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"/usr/bin/sort"}, "/usr/bin\n"},
		{[]string{"stdio.h"}, ".\n"},
		{[]string{"/"}, "/\n"},
		{[]string{"//"}, "/\n"},
		{[]string{"////foo"}, "/\n"},
		{[]string{"////////foo//bar//"}, "////////foo\n"},
		{[]string{"/usr/"}, "/\n"},
		{[]string{"a/b/"}, "a\n"},
		{[]string{"a//b"}, "a\n"},
		{[]string{"//././/"}, "//.\n"},
		{[]string{"dir/file"}, "dir\n"},
		// GNU does not clean: the "." component survives.
		{[]string{"a/./b"}, "a/.\n"},
		{[]string{""}, ".\n"},
		// multiple operands, one line each
		{[]string{"a/b", "/c/d", "e"}, "a\n/c\n.\n"},
		// explicit end-of-options support for path-like names beginning with '-'
		{[]string{"--", "-z", "-a"}, ".\n.\n"},
		// -z: NUL terminators
		{[]string{"-z", "a/b", "c/d"}, "a\x00c\x00"},
		{[]string{"--zero", "a/b"}, "a\x00"},
	}
	for _, c := range cases {
		out, _, code := runTool(t, c.args...)
		if out != c.want || code != 0 {
			t.Errorf("dirname %v = (%q, %d), want (%q, 0)", c.args, out, code, c.want)
		}
	}
}

// POSIX dirname takes a single string operand and scans for '/'. Because
// '/' (0x2F) can never be a byte of any multi-byte character in a
// POSIX-conformant encoding, byte-based scanning yields the correct
// component split regardless of LC_CTYPE. This pins that the non-ASCII
// bytes of a directory component are preserved verbatim.
func TestDirnamePOSIXSingleOperandByteSafety(t *testing.T) {
	cases := []struct {
		arg  string
		want string
	}{
		{"/日本/語", "/日本\n"},
		{"café/x", "café\n"},
		{"日本語", ".\n"},
		{"a/日本/", "a\n"},
	}
	for _, c := range cases {
		out, errb, code := runTool(t, c.arg)
		if out != c.want || code != 0 || errb != "" {
			t.Errorf("dirname %q = (%q, %q, %d), want (%q, 0)", c.arg, out, errb, code, c.want)
		}
	}
}

// panicReader fails the test if standard input is ever read: POSIX
// dirname does not use stdin.
type panicReader struct{ t *testing.T }

func (r panicReader) Read([]byte) (int, error) {
	r.t.Helper()
	r.t.Fatal("dirname must not read standard input")
	return 0, io.EOF
}

// TestDirnameDoesNotConsumeStdin pins the STDIN clause ("Not used.")
// across a successful run and a missing-operand error run.
func TestDirnameDoesNotConsumeStdin(t *testing.T) {
	for _, args := range [][]string{{"a/b"}, {"a/b", "c/d"}, {}} {
		var out, errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:   context.Background(),
			Dir:   t.TempDir(),
			Stdio: tool.Stdio{In: panicReader{t}, Out: &out, Err: &errb},
		}
		cmd.Run(rc, args)
	}
}

func TestDirnameErrors(t *testing.T) {
	_, errb, code := runTool(t)
	if code != 2 || !strings.Contains(errb, "missing operand") {
		t.Errorf("no args: code=%d err=%q", code, errb)
	}
	_, errb, code = runTool(t, "--frobnicate", "x")
	if code != 2 || !strings.Contains(errb, "frobnicate") || !strings.Contains(errb, "pure-Go") {
		t.Errorf("unknown flag: code=%d err=%q", code, errb)
	}
}

func TestDirnameHelpAndVersion(t *testing.T) {
	out, _, code := runTool(t, "--help")
	if code != 0 || !strings.Contains(out, "Usage: dirname") {
		t.Errorf("--help: code=%d out=%q", code, out)
	}
	out, _, code = runTool(t, "--version")
	if code != 0 || !strings.Contains(out, "dirname") {
		t.Errorf("--version: code=%d out=%q", code, out)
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

func TestDirnameWriteErrors(t *testing.T) {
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
			if !strings.Contains(errb.String(), "dirname: write error:") {
				t.Errorf("write failure: stderr=%q, want diagnostic", errb.String())
			}
		})
	}
}

func TestDirnameClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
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
		if ignored && (code != 1 || !strings.Contains(errb.String(), "dirname: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
