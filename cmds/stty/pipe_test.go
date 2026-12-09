//go:build linux || darwin

package sttycmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

func TestSttyClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	for _, args := range [][]string{nil, {"-a"}, {"-g"}, {"size"}, {"baud"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			tty := openTTY(t)

			for _, ignored := range []bool{false, true} {
				var errOut bytes.Buffer
				rc := &tool.RunContext{Ctx: context.Background(), Dir: t.TempDir(), Env: []string{"LC_ALL=C"}, SIGPIPEIgnored: ignored,
					Stdio: tool.Stdio{In: tty, Out: tool.ClosedPipeWriter{}, Err: &errOut}}
				code := cmd.Run(rc, args)
				if !ignored && (code != 0 || errOut.Len() != 0) {
					t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errOut.String())
				}
				if ignored && (code != 1 || !strings.Contains(errOut.String(), "stty: write error:")) {
					t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errOut.String())
				}
			}
		})
	}
}
