package lognamecmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestLOGNAMEClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Dir: t.TempDir(), SIGPIPEIgnored: ignored,
			Stdio: tool.Stdio{In: strings.NewReader(""), Out: tool.ClosedPipeWriter{}, Err: &errOut}}
		code := runWith(rc, nil, func() string { return "tester" })
		if !ignored && (code != 0 || errOut.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errOut.String())
		}
		if ignored && (code != 1 || !strings.Contains(errOut.String(), "logname: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and write error", code, errOut.String())
		}
	}
}
