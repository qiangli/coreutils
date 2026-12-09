package iconvcmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestICONVClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		var errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Dir: t.TempDir(), SIGPIPEIgnored: ignored,
			Stdio: tool.Stdio{In: strings.NewReader("line\n"), Out: tool.ClosedPipeWriter{}, Err: &errOut}}
		code := run(rc, []string{"-f", "UTF-8", "-t", "UTF-8"})
		if !ignored && (code != 0 || errOut.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errOut.String())
		}
		if ignored && (code != 1 || !strings.Contains(errOut.String(), "iconv: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and write error", code, errOut.String())
		}
	}
}
