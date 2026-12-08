//go:build darwin

package pscmd

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
)

// The macOS source (kinfo_proc + kern.procargs2) finds this test process
// with its identity and argv, and ps -axo pid,command lists it.
func TestPSLiveDarwinEnumeratorOwnProcess(t *testing.T) {
	ps, err := (liveProcessSource{}).processes()
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	var self *process
	for i := range ps {
		if ps[i].pid == pid {
			self = &ps[i]
		}
	}
	if self == nil {
		t.Fatalf("own pid %d missing from %d processes", pid, len(ps))
	}
	if self.euid != os.Geteuid() || self.ppid != os.Getppid() || !self.argvKnown ||
		!strings.Contains(self.args, os.Args[0]) || self.start.IsZero() || !self.cpuKnown || self.state == "" {
		t.Fatalf("own process = %+v", *self)
	}
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	if code := run(rc, []string{"-axo", "pid,command"}); code != 0 {
		t.Fatalf("ps -axo: code %d stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "\n"+strconv.Itoa(pid)+" ") && !strings.Contains(out.String(), " "+strconv.Itoa(pid)+" ") {
		t.Fatalf("ps -axo pid,command omits own pid %d", pid)
	}
}
