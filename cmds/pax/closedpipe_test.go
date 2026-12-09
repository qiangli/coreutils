package paxcmd

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestPaxClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	data := listArchiveBytes(t)
	for _, ignored := range []bool{false, true} {
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:            context.Background(),
			SIGPIPEIgnored: ignored,
			Stdio:          tool.Stdio{Out: tool.ClosedPipeWriter{}, Err: &errb},
		}
		opener := func(*tool.RunContext, *options) (io.ReadCloser, error) {
			return &listArchiveReader{Reader: bytes.NewReader(data)}, nil
		}
		code := listModeWithOpener(rc, &options{}, nil, opener)
		if !ignored && (code != 0 || errb.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errb.String())
		}
		if ignored && (code != 1 || !strings.Contains(errb.String(), "pax: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
