package xargscmd

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/qiangli/coreutils/tool"
)

func TestXargsClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	env := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "POSIXLY_CORRECT=") {
			env = append(env, entry)
		}
	}
	for _, ignored := range []bool{false, true} {
		var errb bytes.Buffer
		rc := &tool.RunContext{
			Ctx:            context.Background(),
			SIGPIPEIgnored: ignored,
			Dir:            t.TempDir(),
			Env:            env,
			Stdio:          tool.Stdio{In: strings.NewReader("1\n2\n"), Out: tool.ClosedPipeWriter{}, Err: &errb},
		}
		done := make(chan int, 1)
		go func() { done <- cmd.Run(rc, []string{"-P2", "-n1", "echo"}) }()
		var code int
		select {
		case code = <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("xargs deadlocked on closed pipe")
		}
		if !ignored && (code != 0 || errb.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errb.String())
		}
		if ignored && (code != 1 || !strings.Contains(errb.String(), "xargs: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errb.String())
		}
	}
}
