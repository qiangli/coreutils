package uudecodecmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestUudecodeClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:            context.Background(),
			SIGPIPEIgnored: ignored,
			Dir:            t.TempDir(),
			Stdio:          tool.Stdio{In: strings.NewReader("begin 644 -\n#0V%T\n \nend\n"), Out: tool.ClosedPipeWriter{}, Err: &errb},
		}
		code := cmd.Run(rc, nil)
		if !ignored && (code != 0 || errb.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errb.String())
		}
		if ignored && (code != 1 || !strings.Contains(errb.String(), "uudecode: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
