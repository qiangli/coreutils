package m4cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestM4ClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:            context.Background(),
			SIGPIPEIgnored: ignored,
			Stdio:          tool.Stdio{In: strings.NewReader("hello\n"), Out: tool.ClosedPipeWriter{}, Err: &errb},
			FS:             tool.NewLocalFS(),
		}
		code := run(rc, nil)
		if !ignored && (code != 0 || errb.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errb.String())
		}
		if ignored && (code != 1 || !strings.Contains(errb.String(), "m4: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
