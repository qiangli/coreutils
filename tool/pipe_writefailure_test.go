package tool

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
)

// A closed reader ends quietly unless SIGPIPE is ignored; any other write
// error is always reported.
func TestWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		ignored bool
		code    int
		stderr  string
	}{
		{"closed pipe", io.ErrClosedPipe, false, 0, ""},
		{"EPIPE", syscall.EPIPE, false, 0, ""},
		{"closed pipe, SIGPIPE ignored", io.ErrClosedPipe, true, 1, "yes: write error:"},
		{"disk full", syscall.ENOSPC, false, 1, "yes: write error:"},
		{"other", errors.New("boom"), false, 1, "yes: write error: boom"},
	} {
		var errOut bytes.Buffer
		rc := &RunContext{SIGPIPEIgnored: tc.ignored, Stdio: Stdio{Err: &errOut}}
		if code := WriteFailure(rc, "yes", tc.err); code != tc.code {
			t.Errorf("%s: code = %d, want %d", tc.name, code, tc.code)
		}
		if got := errOut.String(); (tc.stderr == "") != (got == "") || !strings.Contains(got, tc.stderr) {
			t.Errorf("%s: stderr = %q, want %q", tc.name, got, tc.stderr)
		}
	}
	// A caller that formats with SysErr (echo) still gets the closed-pipe rule.
	var quiet bytes.Buffer
	if code := WriteFailure(&RunContext{Stdio: Stdio{Err: &quiet}}, "echo", SysErr(io.ErrClosedPipe)); code != 0 || quiet.Len() != 0 {
		t.Fatalf("SysErr-wrapped closed pipe: code=%d stderr=%q", code, quiet.String())
	}
	if _, err := (ClosedPipeWriter{}).Write([]byte("x")); !IsClosedPipeError(err) {
		t.Fatalf("ClosedPipeWriter error = %v", err)
	}
}
