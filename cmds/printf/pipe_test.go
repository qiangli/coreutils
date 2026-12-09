package printfcmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestPrintfClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Dir: t.TempDir(), Env: []string{"LC_ALL=C"}, SIGPIPEIgnored: ignored,
			Stdio: tool.Stdio{In: strings.NewReader("hello world\n"), Out: tool.ClosedPipeWriter{}, Err: &errOut}}
		code := cmd.Run(rc, []string{"hello\n"})
		if !ignored && (code != 0 || errOut.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errOut.String())
		}
		if ignored && (code != 1 || !strings.Contains(errOut.String(), "printf: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errOut.String())
		}
	}
}
