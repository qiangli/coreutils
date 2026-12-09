package mailxcmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestMailxClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	dir := t.TempDir()
	path := seedMailbox(t, dir, "one")
	for _, ignored := range []bool{false, true} {
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:            context.Background(),
			SIGPIPEIgnored: ignored,
			Dir:            dir,
			Env:            []string{"LOGNAME=alice", "MAIL=" + path},
			Stdio:          tool.Stdio{In: strings.NewReader(""), Out: tool.ClosedPipeWriter{}, Err: &errb},
		}
		code := run(rc, []string{"-H", "-n"})
		if !ignored && (code != 0 || errb.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errb.String())
		}
		if ignored && (code != 1 || !strings.Contains(errb.String(), "mailx: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
