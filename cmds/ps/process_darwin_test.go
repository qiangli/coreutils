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
	ps, err := (liveProcessSource{}).processes(false)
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

// The macOS source reads the environment (BSD e) and the resident and
// virtual sizes (the u format's RSS and VSZ) of the test process.
func TestPSLiveDarwinEnvironmentAndMemory(t *testing.T) {
	ps, err := (liveProcessSource{}).processes(true)
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	for i := range ps {
		if ps[i].pid != pid {
			continue
		}
		self := ps[i]
		if !self.envKnown || !strings.Contains(self.env, "=") || strings.Contains(self.env, "executable_path=") {
			t.Fatalf("own environment = known %v %q", self.envKnown, self.env)
		}
		if !self.rssKnown || self.rss == 0 || !self.vszKnown || self.vsz == 0 || self.memTotal == 0 {
			t.Fatalf("own memory = %+v", self)
		}
		var out, errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
		if code := run(rc, []string{"eww", "-o", "command=", "-p", strconv.Itoa(pid)}); code != 0 || !strings.Contains(out.String(), "=") {
			t.Fatalf("ps eww -o command= -p PID: code %d stdout %q stderr %q", code, out.String(), errOut.String())
		}
		out.Reset()
		if code := run(rc, []string{"aux"}); code != 0 || !strings.HasPrefix(strings.Join(strings.Fields(out.String()), " "), "USER PID %CPU %MEM VSZ RSS TTY STAT START TIME COMMAND") || !strings.Contains(out.String(), " "+strconv.Itoa(pid)+" ") {
			t.Fatalf("ps aux: code %d stdout %.200q stderr %q", code, out.String(), errOut.String())
		}
		return
	}
	t.Fatalf("own pid %d missing from %d processes", pid, len(ps))
}
