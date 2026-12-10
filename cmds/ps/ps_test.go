package pscmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	osuser "os/user"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qiangli/coreutils/pkg/locale"
	"github.com/qiangli/coreutils/tool"
)

func TestPSPIDAndFormat(t *testing.T) {
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	source := fakeProcessSource{ps: []process{{pid: 1, command: "init"}}, uid: 1, tty: "?"}
	code := runWithSource(rc, []string{"-p", "1", "-o", "pid="}, source, time.Now)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "1") {
		t.Fatalf("output=%q", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = runWithSource(rc, []string{"-A", "-o", "pid=Process ID"}, source, time.Now)
	if code != 0 || !strings.HasPrefix(out.String(), "Process ID\n") {
		t.Fatalf("spaced header = (code %d, stdout %q, stderr %q)", code, out.String(), errOut.String())
	}
}

func TestPSExplicitEmptyHeadings(t *testing.T) {
	tests := []struct {
		name string
		cols []column
		ps   []process
		want string
	}{
		{
			name: "single empty heading",
			cols: []column{{name: "pid", header: "", minWidth: len(defaultHeader("pid"))}},
			ps:   []process{{pid: 42}},
			want: " 42\n",
		},
		{
			name: "two empty headings",
			cols: []column{{name: "pid", header: "", minWidth: len(defaultHeader("pid"))}, {name: "ppid", header: "", minWidth: len(defaultHeader("ppid"))}},
			ps:   []process{{pid: 42, ppid: 7}},
			want: " 42    7\n",
		},
		{
			name: "nonempty heading",
			cols: []column{{name: "pid", header: "PID"}},
			ps:   []process{{pid: 42}},
			want: "PID\n42\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			rc := &tool.RunContext{Ctx: context.Background(), Stdio: tool.Stdio{Out: &out}}
			if err := printTable(rc, tt.ps, tt.cols); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != tt.want {
				t.Fatalf("output=%q, want %q", got, tt.want)
			}
		})
	}
}

func TestPSPOSIXSelectionUnionAndDefaults(t *testing.T) {
	base := process{pid: 10, sid: 1, pgid: 5, ruid: 20, euid: 21, rgid: 30, egid: 31, tty: "pts/2"}
	tests := []struct {
		name string
		p    process
		o    options
		want bool
	}{
		{"default same effective uid and tty", base, options{invokerUID: 21, invokerTTY: "/dev/pts/2"}, true},
		{"default rejects another tty", base, options{invokerUID: 21, invokerTTY: "pts/3"}, false},
		{"default rejects another effective uid", base, options{invokerUID: 22, invokerTTY: "pts/2"}, false},
		{"A unions with an unmatched pid", base, options{all: true, pids: map[int]bool{99: true}}, true},
		{"a includes terminal nonleader", base, options{withTerminals: true}, true},
		{"a uses permitted session leader omission", process{pid: 10, sid: 10, tty: "pts/2"}, options{withTerminals: true}, false},
		{"d includes nonleader without terminal", process{pid: 10, sid: 1}, options{descendants: true}, true},
		{"g selects by session ID", base, options{sids: map[int]bool{1: true}}, true},
		{"g does not select by process group ID", base, options{sids: map[int]bool{5: true}}, false},
		{"real group selection", base, options{gids: map[int]bool{30: true}}, true},
		{"effective user selection", base, options{eusers: map[int]bool{21: true}}, true},
		{"real user selection", base, options{rusers: map[int]bool{20: true}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := selected(tt.p, tt.o); got != tt.want {
				t.Fatalf("selected=%v, want %v", got, tt.want)
			}
		})
	}
}

func TestPSAllPOSIXSelectionOptionsEndToEnd(t *testing.T) {
	ps := []process{
		{pid: 10, sid: 10, ruid: 1, euid: 1, rgid: 1, tty: "tty1"},
		{pid: 20, sid: 10, ruid: 3, euid: 2, rgid: 4, tty: "tty1"},
		{pid: 30, sid: 30, ruid: 5, euid: 5, rgid: 5},
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"A", []string{"-A"}, "10\n20\n30"},
		{"a", []string{"-a"}, "20"},
		{"d", []string{"-d"}, "20"},
		{"e", []string{"-e"}, "10\n20\n30"},
		{"g session", []string{"-g", "10"}, "10\n20"},
		{"G real group", []string{"-G", "4"}, "20"},
		{"p pid", []string{"-p", "30"}, "30"},
		{"t filename", []string{"-t", "tty1"}, "10\n20"},
		{"t identifier", []string{"-t", "1"}, "10\n20"},
		{"u effective user", []string{"-u", "2"}, "20"},
		{"U real user", []string{"-U", "3"}, "20"},
		{"inclusive OR", []string{"-p", "30", "-u", "2"}, "20\n30"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append(append([]string(nil), tt.args...), "-o", "pid=")
			var out, errOut bytes.Buffer
			rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
			if code := runWithSource(rc, args, fakeProcessSource{ps: ps, uid: 2, tty: "/dev/tty1"}, time.Now); code != 0 {
				t.Fatalf("code=%d stderr=%q", code, errOut.String())
			}
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			for i := range lines {
				lines[i] = strings.TrimSpace(lines[i])
			}
			if got := strings.Join(lines, "\n"); got != tt.want {
				t.Fatalf("pids=%q, want %q (output %q)", got, tt.want, out.String())
			}
		})
	}

	for _, args := range [][]string{
		{"-f", "-o", "pid="}, {"-l", "-o", "pid="},
		{"-n", "kernel.names", "-o", "pid="}, {"-o", "pid="},
	} {
		var out, errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
		if code := runWithSource(rc, args, fakeProcessSource{ps: ps, uid: 2, tty: "/dev/tty1"}, time.Now); code != 0 || strings.TrimSpace(out.String()) != "20" {
			t.Errorf("non-selection args=%q => code=%d stdout=%q stderr=%q", args, code, out.String(), errOut.String())
		}
	}
}

// -x is the BSD/procps extension (macOS ps(1), procps ps(1)): it lifts the
// "must have a terminal" restriction. It is not an Issue 7 option, so plain
// POSIX invocations are unchanged; -x only widens a selection.
func TestPSXExtensionSelectsProcessesWithoutTerminal(t *testing.T) {
	ps := []process{
		{pid: 10, sid: 10, euid: 2, tty: "/dev/tty1", command: "own-tty", args: "own-tty", argvKnown: true},
		{pid: 20, sid: 20, euid: 2, tty: "?", command: "own-daemon", args: "own-daemon", argvKnown: true},
		{pid: 30, sid: 30, euid: 3, tty: "?", command: "other-daemon", args: "other-daemon", argvKnown: true},
		{pid: 40, sid: 1, euid: 3, tty: "/dev/tty2", command: "other-tty", args: "other-tty", argvKnown: true},
	}
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
		code := runWithSource(rc, args, fakeProcessSource{ps: ps, uid: 2, tty: "/dev/tty1"}, time.Now)
		return code, strings.Join(strings.Fields(out.String()), " "), errOut.String()
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-o", "pid"}, "PID 10"},
		{[]string{"-x", "-o", "pid"}, "PID 10 20"},
		{[]string{"-ax", "-o", "pid"}, "PID 10 20 30 40"},
		{[]string{"-axo", "pid"}, "PID 10 20 30 40"},
		{[]string{"-axo", "pid,command"}, "PID COMMAND 10 own-tty 20 own-daemon 30 other-daemon 40 other-tty"},
		{[]string{"-xp", "30", "-o", "pid"}, "PID 10 20 30"},
		{[]string{"-x", "-o", "pid=x"}, "x 10 20"},
		{[]string{"-ox", "-A"}, ""},
	} {
		code, out, errOut := run(tt.args...)
		if tt.want == "" {
			if code != 2 || !strings.Contains(errOut, `unknown output format "x"`) {
				t.Errorf("%q: an option value is not -x: code=%d stderr=%q", tt.args, code, errOut)
			}
			continue
		}
		if code != 0 || out != tt.want {
			t.Errorf("%q => code=%d stdout=%q stderr=%q, want %q", tt.args, code, out, errOut, tt.want)
		}
	}
}

func TestPSPOSIXListSeparatorsAndFormatHeaders(t *testing.T) {
	numbers, err := numberSet([]string{"1 2", "3,4\t5"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if !numbers[i] {
			t.Errorf("blank/comma-separated numeric list omitted %d: %v", i, numbers)
		}
	}
	ttys, err := stringSet([]string{"tty1 tty2", "pts/3,pts/4\ttty5"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1", "2", "pts/3", "pts/4", "5"} {
		if !ttys[name] {
			t.Errorf("blank/comma-separated terminal list omitted %q: %v", name, ttys)
		}
	}

	cols, err := parseFormat([]string{"pid tty", "args=Full Command"}, options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []column{
		{name: "pid", header: "PID"},
		{name: "tty", header: "TT"},
		{name: "args", header: "Full Command"},
	}
	if !reflect.DeepEqual(cols, want) {
		t.Fatalf("parsed format=%#v, want %#v", cols, want)
	}
	cols, err = parseFormat([]string{"pid=", "args"}, options{})
	if err != nil {
		t.Fatal(err)
	}
	if cols[0].minWidth != len("PID") || cols[0].header != "" || cols[1].header != "COMMAND" {
		t.Fatalf("null/default headers parsed incorrectly: %#v", cols)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestPSPOSIXNameListAcceptedAndOutputErrorsFail(t *testing.T) {
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	source := fakeProcessSource{ps: []process{{pid: 1}}}
	if code := runWithSource(rc, []string{"-n", "kernel.names", "-p", "1", "-o", "pid="}, source, time.Now); code != 0 {
		t.Fatalf("-n must be accepted with a proc-backed enumerator: code=%d stderr=%q", code, errOut.String())
	}

	errOut.Reset()
	rc.Out = failingWriter{err: context.Canceled}
	if err := printTable(rc, []process{{pid: 1}}, []column{{name: "pid"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("printTable error=%v, want context.Canceled", err)
	}
	errOut.Reset()
	if code := runWithSource(rc, []string{"-p", "1", "-o", "pid"}, source, time.Now); code != 1 || !strings.Contains(errOut.String(), "write error") {
		t.Fatalf("run output failure=(code %d, stderr %q), want (1, write error)", code, errOut.String())
	}
}

func TestPSRejectsUnknownFormat(t *testing.T) {
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	if code := run(rc, []string{"-o", "not-a-field"}); code != 2 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
}

func TestPSRejectsEmptyMandatoryOptionArgumentsAndOperands(t *testing.T) {
	tests := [][]string{
		{"-g", ""}, {"-G", ""}, {"-n", ""}, {"-o", ""},
		{"-p", ""}, {"-t", ""}, {"-u", ""}, {"-U", ""}, {"operand"},
		{"-g"}, {"-G"}, {"-n"}, {"-o"}, {"-p"}, {"-t"}, {"-u"}, {"-U"},
	}
	for _, args := range tests {
		var out, errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
		called := false
		code := runWithSource(rc, args, fakeProcessSource{called: &called}, time.Now)
		if code != 2 || called || errOut.Len() == 0 || out.Len() != 0 {
			t.Errorf("args=%q => code=%d called=%v stdout=%q stderr=%q", args, code, called, out.String(), errOut.String())
		}
	}
}

type fakeProcessSource struct {
	ps     []process
	uid    int
	tty    string
	err    error
	called *bool
}

func (s fakeProcessSource) identity() (int, string) { return s.uid, s.tty }
func (s fakeProcessSource) processes(bool) ([]process, error) {
	if s.called != nil {
		*s.called = true
	}
	return append([]process(nil), s.ps...), s.err
}

func TestPSHermeticEnumeratorSelectionOrderingAndFields(t *testing.T) {
	now := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)
	ps := []process{
		{pid: 20, ppid: 2, pgid: 7, ruid: 10, euid: 11, tty: "pts/3", command: "ignored", args: "ignored", start: now.Add(-90 * time.Second)},
		{pid: 10, ppid: 1, pgid: 6, pgidKnown: true, ruid: 11, euid: 10, tty: "pts/2", command: "custom-argv0", args: "custom-argv0 one two", start: now.Add(-2 * time.Hour), cpu: 90 * time.Second, cpuKnown: true, flags: 5, flagsKnown: true, state: "S", priority: 20, priorityKnown: true, addr: 4096, addrKnown: true, wchan: "futex_wait"},
	}
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C", "TZ=UTC"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	code := runWithSource(rc, []string{"-p", "10", "-o", "pid=,ppid=,pgid=,f=,s=,pri=,addr=,wchan=,pcpu=,etime=,time=,comm=,args="}, fakeProcessSource{ps: ps, uid: 10, tty: "pts/2"}, func() time.Time { return now })
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	want := " 10    1    6 5 S  20 1000 futex_wait  1.2 02:00:00 00:01:30 custom-argv0 custom-argv0 one two\n"
	if got := out.String(); got != want {
		t.Fatalf("output=%q, want %q", got, want)
	}
}

func TestPSPOSIXDurationShapes(t *testing.T) {
	tests := []struct {
		d                    time.Duration
		wantElapsed, wantCPU string
	}{
		{5*time.Minute + 6*time.Second, "05:06", "00:05:06"},
		{2*time.Hour + 3*time.Minute + 4*time.Second, "02:03:04", "02:03:04"},
		{49*time.Hour + 2*time.Minute + 3*time.Second, "2-01:02:03", "2-01:02:03"},
	}
	for _, tt := range tests {
		if got := elapsed(tt.d); got != tt.wantElapsed {
			t.Errorf("elapsed(%v)=%q, want %q", tt.d, got, tt.wantElapsed)
		}
		if got := cpuTime(tt.d); got != tt.wantCPU {
			t.Errorf("cpuTime(%v)=%q, want %q", tt.d, got, tt.wantCPU)
		}
	}
}

func TestPSXSIStandardDefaultLayouts(t *testing.T) {
	tests := []struct {
		name    string
		opts    options
		want    []string
		headers []string
	}{
		{"default", options{}, []string{"pid", "tty", "time", "comm"}, []string{"PID", "TTY", "TIME", "CMD"}},
		{"full", options{full: true}, []string{"user", "pid", "ppid", "c", "start", "tty", "time", "args"}, []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}},
		{"long", options{long: true}, []string{"f", "s", "uid", "pid", "ppid", "c", "pri", "nice", "addr", "sz", "wchan", "tty", "time", "comm"}, []string{"F", "S", "UID", "PID", "PPID", "C", "PRI", "NI", "ADDR", "SZ", "WCHAN", "TTY", "TIME", "CMD"}},
		{"full long", options{full: true, long: true}, []string{"f", "s", "user", "pid", "ppid", "c", "pri", "nice", "addr", "sz", "wchan", "start", "tty", "time", "args"}, []string{"F", "S", "UID", "PID", "PPID", "C", "PRI", "NI", "ADDR", "SZ", "WCHAN", "STIME", "TTY", "TIME", "CMD"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cols, err := parseFormat(nil, tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(cols) != len(tt.want) {
				t.Fatalf("columns=%#v", cols)
			}
			for i := range cols {
				if cols[i].name != tt.want[i] || cols[i].header != tt.headers[i] {
					t.Fatalf("column[%d]=%#v, want %s/%s", i, cols[i], tt.want[i], tt.headers[i])
				}
			}
		})
	}
}

func TestPSFullUIDIsLoginNameAndExplicitUIDStaysNumeric(t *testing.T) {
	uid := os.Geteuid()
	current, err := osuser.Current()
	if err != nil || current.Username == "" {
		t.Skip("current login name unavailable")
	}
	cols, err := parseFormat(nil, options{full: true})
	if err != nil {
		t.Fatal(err)
	}
	if cols[0] != (column{name: "user", header: "UID"}) {
		t.Fatalf("-f UID column=%#v, want textual user with UID heading", cols[0])
	}
	p := process{euid: uid}
	if got := value(p, "user"); got != current.Username {
		t.Fatalf("-f user value=%q, want login name %q", got, current.Username)
	}
	if got := value(p, "uid"); got != strconv.Itoa(uid) {
		t.Fatalf("explicit -o uid value=%q, want numeric %d", got, uid)
	}
}

func TestPSIdentityLookupAndNumericFallback(t *testing.T) {
	origUserName, origGroupName := lookupUserName, lookupGroupName
	origUserID, origGroupID := lookupUserID, lookupGroupID
	t.Cleanup(func() {
		lookupUserName, lookupGroupName = origUserName, origGroupName
		lookupUserID, lookupGroupID = origUserID, origGroupID
	})
	lookupUserName = func(name string) (*osuser.User, error) {
		if name == "alice" {
			return &osuser.User{Uid: "42", Username: name}, nil
		}
		return nil, osuser.UnknownUserError(name)
	}
	lookupGroupName = func(name string) (*osuser.Group, error) {
		if name == "staff" {
			return &osuser.Group{Gid: "7", Name: name}, nil
		}
		return nil, errors.New("unknown group")
	}
	lookupUserID = func(id string) (*osuser.User, error) {
		switch id {
		case "42":
			return &osuser.User{Uid: id, Username: "alice"}, nil
		case "43":
			return &osuser.User{Uid: id}, nil
		}
		return nil, osuser.UnknownUserError(id)
	}
	lookupGroupID = func(id string) (*osuser.Group, error) {
		if id == "7" {
			return &osuser.Group{Gid: id, Name: "staff"}, nil
		}
		return nil, errors.New("identity service unavailable")
	}
	users, err := numberSet([]string{"alice", "99"}, lookupUser)
	if err != nil || !users[42] || !users[99] {
		t.Fatalf("user list=%v, err=%v", users, err)
	}
	groups, err := numberSet([]string{"staff", "8"}, lookupGroup)
	if err != nil || !groups[7] || !groups[8] {
		t.Fatalf("group list=%v, err=%v", groups, err)
	}
	if got := userName(42); got != "alice" {
		t.Fatalf("resolved user=%q", got)
	}
	if got := userName(43); got != "43" {
		t.Fatalf("empty textual user fallback=%q", got)
	}
	if got := userName(44); got != "44" {
		t.Fatalf("failed user lookup fallback=%q", got)
	}
	if got := groupName(7); got != "staff" {
		t.Fatalf("resolved group=%q", got)
	}
	if got := groupName(8); got != "8" {
		t.Fatalf("failed group lookup fallback=%q", got)
	}
}

func TestPSCombinedFullLongFlagsAreAdditive(t *testing.T) {
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C", "TZ=UTC"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	p := process{pid: 1, state: "S", start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), command: "init", args: "init --full", argvKnown: true}
	if code := runWithSource(rc, []string{"-A", "-fl"}, fakeProcessSource{ps: []process{p}}, func() time.Time { return time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC) }); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	line, _, _ := strings.Cut(out.String(), "\n")
	want := []string{"F", "S", "UID", "PID", "PPID", "C", "PRI", "NI", "ADDR", "SZ", "WCHAN", "STIME", "TTY", "TIME", "CMD"}
	if got := strings.Fields(line); !reflect.DeepEqual(got, want) {
		t.Fatalf("-fl headings=%q, want %q (output %q)", got, want, out.String())
	}
	if !strings.Contains(out.String(), "init --full") {
		t.Fatalf("-fl did not retain full arguments: %q", out.String())
	}
}

func TestPSZombieArgumentsAreDefunct(t *testing.T) {
	p := process{state: "Z", command: "child", args: "child --still-present-in-proc"}
	if got := value(p, "args"); got != p.args {
		t.Fatalf("explicit zombie args=%q, want unchanged %q", got, p.args)
	}
	if got := value(p, "comm"); got != p.command {
		t.Fatalf("explicit zombie comm=%q, want unchanged %q", got, p.command)
	}
}

func TestPSStandardLayoutsMissingArgvAndZombie(t *testing.T) {
	now := time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		flag       string
		p          process
		wantSuffix string
	}{
		{"default missing argv keeps command", "", process{command: "child", args: "child"}, "child"},
		{"full missing argv brackets command", "-f", process{command: "child", args: "child"}, "[child]"},
		{"long missing argv keeps command", "-l", process{command: "child", args: "child"}, "child"},
		{"full long missing argv brackets command", "-fl", process{command: "child", args: "child"}, "[child]"},
		{"default zombie marked", "", process{state: "Z", command: "child", args: "child --arg", argvKnown: true}, "child <defunct>"},
		{"full zombie marked", "-f", process{state: "Z", command: "child", args: "child --arg", argvKnown: true}, "child --arg <defunct>"},
		{"long zombie marked", "-l", process{state: "Z", command: "child", args: "child --arg", argvKnown: true}, "child <defunct>"},
		{"full long zombie marked", "-fl", process{state: "Z", command: "child", args: "child --arg", argvKnown: true}, "child --arg <defunct>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.p
			p.pid, p.start = 1, now.Add(-time.Hour)
			args := []string{"-A"}
			if tt.flag != "" {
				args = append(args, tt.flag)
			}
			var out, errOut bytes.Buffer
			rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C", "TZ=UTC"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
			if code := runWithSource(rc, args, fakeProcessSource{ps: []process{p}}, func() time.Time { return now }); code != 0 {
				t.Fatalf("code=%d stderr=%q", code, errOut.String())
			}
			lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if got := lines[len(lines)-1]; !strings.HasSuffix(got, tt.wantSuffix) {
				t.Fatalf("data line=%q, want suffix %q (all output %q)", got, tt.wantSuffix, out.String())
			}
		})
	}

	// Explicit -o fields remain their specified argv[0]/argument strings and
	// do not inherit the standard-layout annotations above.
	zombie := process{pid: 1, state: "Z", command: "child", args: "child --arg", argvKnown: true}
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	if code := runWithSource(rc, []string{"-A", "-o", "comm=,args="}, fakeProcessSource{ps: []process{zombie}}, time.Now); code != 0 {
		t.Fatalf("explicit -o code=%d stderr=%q", code, errOut.String())
	}
	if got := strings.TrimSpace(out.String()); got != "child child --arg" {
		t.Fatalf("explicit -o output=%q", got)
	}
}

func TestPSPOSIXRequiredFormatNamesAndHeaders(t *testing.T) {
	want := map[string]string{
		"ruser": "RUSER", "user": "USER", "rgroup": "RGROUP", "group": "GROUP",
		"pid": "PID", "ppid": "PPID", "pgid": "PGID", "pcpu": "%CPU",
		"vsz": "VSZ", "nice": "NI", "etime": "ELAPSED", "time": "TIME",
		"tty": "TT", "comm": "COMMAND", "args": "COMMAND",
	}
	for name, header := range want {
		if !knownColumn(name) {
			t.Errorf("required format name %q is not recognized", name)
		}
		if got := defaultHeader(name); got != header {
			t.Errorf("defaultHeader(%q)=%q, want %q", name, got, header)
		}
	}
	p := process{}
	tf, _ := locale.ResolveTime([]string{"LC_ALL=C"})
	render := renderContext{now: time.Now(), tf: tf, loc: time.UTC}
	for _, name := range []string{"pgid", "pcpu", "vsz", "nice", "etime"} {
		if got := valueAt(p, name, render); got != "-" {
			t.Errorf("unavailable %s=%q, want permitted hyphen", name, got)
		}
	}
	p.ruid, p.euid, p.rgid, p.egid = -1, -1, -1, -1
	for _, name := range []string{"uid", "gid", "user", "ruser", "group", "rgroup"} {
		if got := valueAt(p, name, render); got != "-" {
			t.Errorf("unavailable %s=%q, want hyphen", name, got)
		}
	}
}

func TestPSTerminalFormatMatchesWhoAndWchanDistinguishesRunning(t *testing.T) {
	p := process{tty: "/dev/tty04", wchan: "0", wchanKnown: true}
	if got := value(p, "tty"); got != "tty04" {
		t.Fatalf("tty value=%q, want who-compatible tty04", got)
	}
	if got := value(p, "wchan"); got != "" {
		t.Fatalf("known running wchan=%q, want blank", got)
	}
	p.wchanKnown = false
	p.wchan = ""
	if got := value(p, "wchan"); got != "-" {
		t.Fatalf("unavailable wchan=%q, want hyphen", got)
	}
	for _, name := range []string{"tty04", "04", "/dev/tty04"} {
		set, err := stringSet([]string{name})
		if err != nil || !set[terminalKey(p.tty)] {
			t.Errorf("terminal selector %q => %v, %v", name, set, err)
		}
	}
}

func TestPSEnvironmentIsInvocationLocal(t *testing.T) {
	now := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)
	p := process{pid: 7, start: time.Date(2026, time.March, 4, 10, 0, 0, 0, time.UTC), args: "abcdefghijklmno"}
	older := p
	older.start = time.Date(2026, time.March, 1, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		env  []string
		args []string
		p    process
		want string
	}{
		{"COLUMNS bounds every line", []string{"LC_ALL=C", "COLUMNS=10"}, []string{"-A", "-o", "pid,args"}, p, " PID COMMA\n   7 abcde\n"},
		{"TZ controls recent start", []string{"LC_ALL=C", "TZ=EST5"}, []string{"-A", "-o", "start="}, p, "05:00:00\n"},
		{"LC_TIME controls old start", []string{"LC_ALL=", "LANG=C", "LC_TIME=de_DE.UTF-8", "TZ=UTC"}, []string{"-A", "-o", "start="}, older, "Mär  1\n"},
		{"LC_ALL overrides LC_TIME", []string{"LC_ALL=C", "LC_TIME=fr_FR.UTF-8", "TZ=UTC"}, []string{"-A", "-o", "start="}, older, "Mar  1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			rc := &tool.RunContext{Ctx: context.Background(), Env: tt.env, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
			if code := runWithSource(rc, tt.args, fakeProcessSource{ps: []process{tt.p}}, func() time.Time { return now }); code != 0 {
				t.Fatalf("code=%d stderr=%q", code, errOut.String())
			}
			if got := out.String(); got != tt.want {
				t.Fatalf("output=%q, want %q", got, tt.want)
			}
		})
	}

	called := false
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_TIME=fr_FR.UTF-8"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	if code := runWithSource(rc, []string{"-A"}, fakeProcessSource{called: &called}, time.Now); code != 1 || called || !strings.Contains(errOut.String(), "LC_TIME") {
		t.Fatalf("unsupported locale=(code %d, called %v, stderr %q)", code, called, errOut.String())
	}

	errOut.Reset()
	rc.Env = []string{"LC_ALL=C"}
	if code := runWithSource(rc, []string{"-A"}, fakeProcessSource{err: errors.New("enumerator failed")}, time.Now); code != 1 || !strings.Contains(errOut.String(), "enumerator failed") {
		t.Fatalf("enumerator failure=(code %d, stderr %q)", code, errOut.String())
	}
}

func TestPSDisplayColumnsPresenceAndValidation(t *testing.T) {
	for _, tt := range []struct {
		env  []string
		want int
	}{{nil, 0}, {[]string{"COLUMNS="}, 0}, {[]string{"COLUMNS=no"}, 0}, {[]string{"COLUMNS=-2"}, 0}, {[]string{"COLUMNS=3", "COLUMNS=12"}, 12}} {
		rc := &tool.RunContext{Env: tt.env, Stdio: tool.Stdio{Out: &bytes.Buffer{}}}
		if got := displayColumns(rc); got != tt.want {
			t.Errorf("displayColumns(%q)=%s, want %d", tt.env, strconv.Itoa(got), tt.want)
		}
	}
}

func TestPSColumnsUsesLocaleTextColumns(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		in   string
		cols int
		want string
	}{
		{"C counts UTF-8 bytes separately", []string{"LC_ALL=C"}, "éX\n", 2, "é\n"},
		{"de UTF-8 wide rune occupies two", []string{"LC_ALL=de_DE.UTF-8"}, "界X\n", 2, "界\n"},
		{"de UTF-8 combining rune occupies zero", []string{"LC_ALL=de_DE.UTF-8"}, "e\u0301X\n", 2, "e\u0301X\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			multibyte := utf8Locale(locale.Resolve(tt.env, locale.CType))
			if err := writeLimited(&out, []byte(tt.in), tt.cols, multibyte); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != tt.want {
				t.Fatalf("limited output=%q, want %q (multibyte=%v)", got, tt.want, multibyte)
			}
		})
	}
}

func TestPSEnrichLinuxProcFixture(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux procfs evidence")
	}
	const pid = 4242
	files := map[string]string{
		"/proc/4242/stat":    "4242 (name with ) char) Z 1 2 3 34817 0 4194560 0 0 0 0 120 30 0 0 20 5 1 0 100 8192 2 0 4096",
		"/proc/stat":         "cpu  1 2 3 4\nbtime 1700000000\n",
		"/proc/4242/status":  "Name:\tfixture\nUid:\t101\t102\t103\t104\nGid:\t201\t202\t203\t204\n",
		"/proc/4242/wchan":   "futex_wait_queue\n",
		"/proc/4242/statm":   "2 1 0 1 0 0 0\n",
		"/proc/meminfo":      "MemTotal:       16384 kB\nMemFree:  1 kB\n",
		"/proc/4242/environ": "PATH=/bin\x00HOME=/root\x00",
	}
	files["/proc/self/auxv"] = string(auxvClockTicks(128))
	readFile := func(name string) ([]byte, error) {
		if value, ok := files[name]; ok {
			return []byte(value), nil
		}
		return nil, os.ErrNotExist
	}
	p := process{pid: pid, args: "stale zombie argv"}
	enrichWithReader(&p, readFile)
	if p.state != "Z" || p.ppid != 1 || p.pgid != 2 || p.sid != 3 || !p.pgidKnown {
		t.Fatalf("identity/state not parsed: %#v", p)
	}
	if got := standardCommand(p, false); got != "name with ) char <defunct>" {
		t.Fatalf("procfs zombie standard command=%q", got)
	}
	if p.tty != "pts/1" {
		t.Fatalf("tty=%q, want pts/1", p.tty)
	}
	if p.ruid != 101 || p.euid != 102 || p.rgid != 201 || p.egid != 202 {
		t.Fatalf("real/effective IDs not parsed: %#v", p)
	}
	if !p.flagsKnown || p.flags != 4194560 || !p.priorityKnown || p.priority != 20 || !p.niceKnown || p.nice != 5 {
		t.Fatalf("flags/priority/nice not parsed: %#v", p)
	}
	wantCPU := 150 * time.Second / 128
	if !p.cpuKnown || p.cpu != wantCPU || !p.vszKnown || p.vsz != 8192 || !p.szKnown || p.sz != 2 || !p.addrKnown || p.addr != 4096 || p.wchan != "futex_wait_queue" {
		t.Fatalf("resource fields not parsed: %#v", p)
	}
	wantStart := time.Unix(1700000000, 0).Add(100 * time.Second / 128)
	if !p.start.Equal(wantStart) {
		t.Fatalf("start=%s, want stat field 22 plus btime = %s", p.start, wantStart)
	}
	if !p.rssKnown || p.rss != 2*uint64(os.Getpagesize()) || p.memTotal != 16384*1024 {
		t.Fatalf("rss (stat field 24 pages) / MemTotal not parsed: %#v", p)
	}
	if p.envKnown {
		t.Fatalf("environment read without the BSD e option: %#v", p)
	}
}

func auxvClockTicks(ticks uint64) []byte {
	word := strconv.IntSize / 8
	b := make([]byte, 4*word)
	if word == 8 {
		binary.NativeEndian.PutUint64(b, 17)
		binary.NativeEndian.PutUint64(b[word:], ticks)
	} else {
		binary.NativeEndian.PutUint32(b, 17)
		binary.NativeEndian.PutUint32(b[word:], uint32(ticks))
	}
	return b
}

func TestPSLinuxTimingUnavailableDoesNotInventValues(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux procfs evidence")
	}
	readFile := func(name string) ([]byte, error) {
		if name == "/proc/9/stat" {
			return []byte("9 (p) S 1 2 3 0 0 0 0 0 0 0 100 50 0 0 20 0 1 0 12345 4096 1 0 0"), nil
		}
		return nil, os.ErrNotExist
	}
	p := process{pid: 9}
	if !enrichWithReader(&p, readFile) {
		t.Fatal("valid stat row was discarded")
	}
	if p.cpuKnown || !p.start.IsZero() {
		t.Fatalf("missing AT_CLKTCK/btime invented timing: %#v", p)
	}
	if enrichWithReader(&process{pid: 10}, readFile) {
		t.Fatal("missing per-process stat row was retained")
	}
}

func TestPSLiveWindowsEnumeratorOwnProcess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows Toolhelp evidence")
	}
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{
		Ctx:   context.Background(),
		Env:   []string{"LC_ALL=C"},
		Stdio: tool.Stdio{Out: &out, Err: &errOut},
	}
	pid := strconv.Itoa(os.Getpid())
	args := []string{"-p", pid, "-o", "pid=,ppid=,time=,etime=,user=,pgid=,comm="}
	if code := run(rc, args); code != 0 {
		t.Fatalf("live Windows ps: code %d, stderr %q", code, errOut.String())
	}
	fields := strings.Fields(out.String())
	if len(fields) < 7 || fields[0] != pid || fields[1] != strconv.Itoa(os.Getppid()) ||
		fields[2] == "-" || fields[3] == "-" || !strings.HasPrefix(fields[4], "S-1-") || fields[5] != "-" {
		t.Fatalf("unexpected fields for own process: %q", out.String())
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(out.String()), filepath.Base(exe)) {
		t.Fatalf("own executable missing: %q", out.String())
	}
}

func TestPSLiveLinuxEnumeratorOwnProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux procfs evidence")
	}
	ps, err := (liveProcessSource{}).processes(false)
	if err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	for _, p := range ps {
		if p.pid != pid {
			continue
		}
		if p.ppid != os.Getppid() || p.pgid <= 0 || p.sid <= 0 {
			t.Fatalf("live process hierarchy invalid: %#v", p)
		}
		if p.ruid != os.Getuid() || p.euid != os.Geteuid() || p.rgid != os.Getgid() || p.egid != os.Getegid() {
			t.Fatalf("live identity invalid: %#v", p)
		}
		if p.command == "" || p.args == "" || p.state == "" || !p.flagsKnown || !p.priorityKnown || !p.niceKnown || !p.cpuKnown || !p.vszKnown || p.vsz == 0 || !p.szKnown || p.sz == 0 || p.start.IsZero() {
			t.Fatalf("live Linux fields incomplete: %#v", p)
		}
		return
	}
	t.Fatalf("own pid %s absent from %s", strconv.Itoa(pid), summarizePIDs(ps))
}

func summarizePIDs(ps []process) string {
	var ids []string
	for i, p := range ps {
		if i == 8 {
			ids = append(ids, "...")
			break
		}
		ids = append(ids, fmt.Sprint(p.pid))
	}
	return "[" + strings.Join(ids, ",") + "]"
}

type psClosedPipe struct{}

func (psClosedPipe) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// ps -ax | head: the reader exits early. Like cat, ps ends quietly unless the
// shell ignores SIGPIPE, in which case the write error is reported.
func TestPSClosedPipeEndsQuietlyUnlessSIGPIPEIgnored(t *testing.T) {
	ps := []process{{pid: 1, sid: 1, euid: 2, tty: "?", command: "init", args: "init", argvKnown: true}}
	for _, ignored := range []bool{false, true} {
		var errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C"}, SIGPIPEIgnored: ignored,
			Stdio: tool.Stdio{Out: psClosedPipe{}, Err: &errOut}}
		code := runWithSource(rc, []string{"-ax"}, fakeProcessSource{ps: ps, uid: 2, tty: "?"}, time.Now)
		if !ignored && (code != 0 || errOut.Len() != 0) {
			t.Fatalf("default SIGPIPE: code=%d stderr=%q, want quiet 0", code, errOut.String())
		}
		if ignored && (code != 1 || !strings.Contains(errOut.String(), "ps: write error:")) {
			t.Fatalf("ignored SIGPIPE: code=%d stderr=%q, want 1 and a diagnostic", code, errOut.String())
		}
	}
}

// The dash-less BSD option word (procps ps(1) "BSD options"; macOS ps(1)):
// ps aux, ps ax, ps axo FORMAT, ps eww. Each letter keeps its documented
// meaning: a lifts the "only yourself" restriction (every process with a
// terminal, session leaders included), x adds processes without a terminal,
// u is the user-oriented format, e appends the environment to the command,
// w widens to 132 columns and ww removes the limit. POSIX dash forms are
// untouched; any other operand is still a usage error.
func TestPSBSDOptionWords(t *testing.T) {
	// The u format's USER column resolves uids through the passwd database,
	// so the fixture stubs the resolver: on Linux uids 2 and 3 are bin and
	// sys, on macOS they are unknown, and either answer is host-dependent.
	origUserID := lookupUserID
	t.Cleanup(func() { lookupUserID = origUserID })
	lookupUserID = func(id string) (*osuser.User, error) {
		switch id {
		case "2":
			return &osuser.User{Uid: id, Username: "owner"}, nil
		case "3":
			return &osuser.User{Uid: id, Username: "other"}, nil
		}
		return nil, osuser.UnknownUserError(id)
	}
	now := time.Date(2026, time.December, 10, 12, 0, 0, 0, time.UTC)
	ps := []process{
		{pid: 10, sid: 10, euid: 2, tty: "/dev/tty1", command: "own-tty", args: "own-tty", argvKnown: true, state: "S", start: now.Add(-time.Hour), cpuKnown: true, cpu: time.Second, rss: 2048 * 1024, rssKnown: true, memTotal: 1 << 30, vsz: 4096 * 1024, vszKnown: true},
		{pid: 20, sid: 20, euid: 2, tty: "?", command: "own-daemon", args: "own-daemon", argvKnown: true, env: "PATH=/bin HOME=/root", envKnown: true, state: "S"},
		{pid: 30, sid: 30, euid: 3, tty: "?", command: "other-daemon", args: "other-daemon", argvKnown: true, state: "S"},
		{pid: 40, sid: 1, euid: 3, tty: "/dev/tty2", command: "other-tty", args: "other-tty", argvKnown: true, state: "R"},
	}
	run := func(env []string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: append([]string{"LC_ALL=C", "TZ=UTC"}, env...), Stdio: tool.Stdio{Out: &out, Err: &errOut}}
		code := runWithSource(rc, args, fakeProcessSource{ps: ps, uid: 2, tty: "/dev/tty1"}, func() time.Time { return now })
		return code, out.String(), errOut.String()
	}
	fields := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, tt := range []struct {
		name string
		env  []string
		args []string
		want string // whitespace-normalized stdout
	}{
		// a: every process with a controlling terminal, session leaders too.
		{"a", nil, []string{"a", "-o", "pid"}, "PID 10 40"},
		// x: the invoker's own processes on any terminal or none.
		{"x", nil, []string{"x", "-o", "pid"}, "PID 10 20"},
		// ax: every process, default POSIX layout.
		{"ax", nil, []string{"ax"}, "PID TTY TIME CMD 10 tty1 00:00:01 own-tty 20 ? - own-daemon 30 ? - other-daemon 40 tty2 - other-tty"},
		// aux: every process in the procps user-oriented format.
		{"aux", nil, []string{"aux"}, "USER PID %CPU %MEM VSZ RSS TTY STAT START TIME COMMAND " +
			"owner 10 0.0 0.2 4096 2048 tty1 Ss 11:00 00:00:01 own-tty " +
			"owner 20 - - - - ? Ss - - own-daemon " +
			"other 30 - - - - ? Ss - - other-daemon " +
			"other 40 - - - - tty2 R - - other-tty"},
		// axo FORMAT: the format is the rest of the word or the next argument.
		{"axo inline", nil, []string{"axo", "pid,command"}, "PID COMMAND 10 own-tty 20 own-daemon 30 other-daemon 40 other-tty"},
		{"axo joined", nil, []string{"axopid,comm"}, "PID COMMAND 10 own-tty 20 own-daemon 30 other-daemon 40 other-tty"},
		// u with -o: the explicit format wins, as for -f and -l.
		{"u with -o", nil, []string{"u", "-o", "pid", "-p", "10"}, "PID 10"},
		// e: the environment follows the command; unknown environments add nothing.
		{"e known env", nil, []string{"e", "-o", "command=", "-p", "20"}, "own-daemon PATH=/bin HOME=/root"},
		{"e unknown env", nil, []string{"e", "-o", "command=", "-p", "30"}, "other-daemon"},
		{"e only on args", nil, []string{"e", "-o", "comm=", "-p", "20"}, "own-daemon"},
		// w / ww: 132 columns, then unlimited. COLUMNS=12 alone truncates.
		{"narrow", []string{"COLUMNS=12"}, []string{"-o", "command=", "-p", "20"}, "own-daemon"},
		{"eww", []string{"COLUMNS=12"}, []string{"eww", "-o", "command=", "-p", "20"}, "own-daemon PATH=/bin HOME=/root"},
		{"w", []string{"COLUMNS=12"}, []string{"w", "-o", "command=,pid=", "-p", "20"}, "own-daemon 20"},
		{"e w w", []string{"COLUMNS=12"}, []string{"e", "w", "w", "-o", "command=", "-p", "20"}, "own-daemon PATH=/bin HOME=/root"},
		// Mixed with POSIX options: option values are never read as BSD words.
		{"after -o value", nil, []string{"-o", "pid", "aux"}, "PID 10 20 30 40"},
		{"after -p value", nil, []string{"-p", "30", "ax", "-o", "pid"}, "PID 10 20 30 40"},
		{"after --format value", nil, []string{"--format", "pid", "ax"}, "PID 10 20 30 40"},
		{"after --format=value", nil, []string{"--format=pid", "ax"}, "PID 10 20 30 40"},
	} {
		code, out, errOut := run(tt.env, tt.args...)
		if code != 0 || fields(out) != tt.want {
			t.Errorf("%s %q => code=%d stdout=%q stderr=%q, want %q", tt.name, tt.args, code, out, errOut, tt.want)
		}
	}
	// w widens a narrower window to exactly 132 columns.
	wide := ps[1]
	wide.args = strings.Repeat("y", 200)
	wideSource := fakeProcessSource{ps: []process{wide}, uid: 2, tty: "/dev/tty1"}
	var out, errOut bytes.Buffer
	rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C", "COLUMNS=12"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
	if code := runWithSource(rc, []string{"w", "-o", "command=", "-p", "20"}, wideSource, time.Now); code != 0 || out.String() != strings.Repeat("y", 132)+"\n" {
		t.Errorf("w: code=%d stdout=%q (len %d) stderr=%q, want 132 y's", code, out.String(), out.Len(), errOut.String())
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"aux", "foo"}, `unexpected operand "foo"`},
		{[]string{"foo"}, "a BSD option word uses only the letters a, e, u, w, x and o FORMAT"},
		{[]string{"auxz"}, `unexpected operand "auxz"`},
		{[]string{"1234"}, `unexpected operand "1234"`},
		{[]string{"axo"}, "flag needs an argument: 'o'"},
		{[]string{"-ef", "--", "aux"}, `unexpected operand "aux"`},
	} {
		code, out, errOut := run(nil, tt.args...)
		if code != 2 || out != "" || !strings.Contains(errOut, tt.want) {
			t.Errorf("%q => code=%d stdout=%q stderr=%q, want exit 2 mentioning %q", tt.args, code, out, errOut, tt.want)
		}
	}
	// POSIX dash forms are unchanged by the BSD scan.
	if code, out, errOut := run(nil, "-ef"); code != 0 || !strings.HasPrefix(fields(out), "UID PID PPID C STIME TTY TIME CMD") || strings.Count(out, "\n") != 5 {
		t.Errorf("-ef => code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	// -e is the POSIX selection option (every process), not BSD e.
	if code, out, errOut := run(nil, "-e", "-o", "command="); code != 0 || fields(out) != "own-tty own-daemon other-daemon other-tty" {
		t.Errorf("-e => code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// procps ps(1) format keywords the BSD forms and agents use: lstart (full
// start time, ctime shape), etimes (elapsed seconds), start_time and its
// alias stime (HH:MM today, MmmDD this year, else the year), stat (state
// plus modifiers), rss (KiB) and pmem (%MEM).
func TestPSProcpsFormatKeywords(t *testing.T) {
	now := time.Date(2026, time.December, 10, 14, 30, 0, 0, time.UTC)
	today := process{pid: 1, sid: 1, state: "S", nice: 0, niceKnown: true, start: time.Date(2026, time.December, 10, 9, 5, 7, 0, time.UTC), rss: 3 * 1024 * 1024, rssKnown: true, memTotal: 48 * 1024 * 1024}
	thisYear := process{pid: 2, sid: 9, state: "R", nice: 5, niceKnown: true, start: time.Date(2026, time.March, 4, 23, 59, 0, 0, time.UTC)}
	lastYear := process{pid: 3, sid: 3, state: "T", nice: -5, niceKnown: true, start: time.Date(2025, time.July, 1, 0, 0, 0, 0, time.UTC)}
	unknown := process{pid: 4, sid: 4}
	run := func(p process, format string) string {
		var out, errOut bytes.Buffer
		rc := &tool.RunContext{Ctx: context.Background(), Env: []string{"LC_ALL=C", "TZ=UTC"}, Stdio: tool.Stdio{Out: &out, Err: &errOut}}
		if code := runWithSource(rc, []string{"-p", strconv.Itoa(p.pid), "-o", format}, fakeProcessSource{ps: []process{p}, uid: 0, tty: ""}, func() time.Time { return now }); code != 0 {
			t.Fatalf("%q: code=%d stderr=%q", format, code, errOut.String())
		}
		return out.String()
	}
	for _, tt := range []struct {
		p      process
		format string
		want   string
	}{
		{today, "lstart", "STARTED\nThu Dec 10 09:05:07 2026\n"},
		{today, "lstart=", "Thu Dec 10 09:05:07 2026\n"},
		{unknown, "lstart=", "      -\n"},
		{today, "etimes", "ELAPSED\n19493\n"},
		{unknown, "etimes=", "      -\n"},
		{today, "etime=,etimes=", "05:24:53   19493\n"},
		{today, "start_time", "START\n09:05\n"},
		{thisYear, "stime", "STIME\nMar04\n"},
		{lastYear, "start_time=", " 2025\n"},
		{unknown, "stime=", "    -\n"},
		{today, "stat", "STAT\nSs\n"},
		{thisYear, "stat=", "  RN\n"},
		{lastYear, "stat=", " T<s\n"},
		{unknown, "stat=", "   -\n"},
		{today, "rss,pmem", "  RSS %MEM\n 3072 6.2\n"},
		{unknown, "rss=,pmem=", "  -    -\n"},
	} {
		if got := run(tt.p, tt.format); got != tt.want {
			t.Errorf("-o %s on pid %d = %q, want %q", tt.format, tt.p.pid, got, tt.want)
		}
	}
	// The ps -o pid,ppid,lstart,args -p PID form from the field report.
	if got := run(today, "pid,ppid,lstart,args"); !strings.HasPrefix(strings.Join(strings.Fields(got), " "), "PID PPID STARTED COMMAND 1 0 Thu Dec 10 09:05:07 2026") {
		t.Errorf("pid,ppid,lstart,args = %q", got)
	}
	// Default headers follow procps.
	for name, header := range map[string]string{"lstart": "STARTED", "etimes": "ELAPSED", "start_time": "START", "stime": "STIME", "stat": "STAT", "rss": "RSS", "pmem": "%MEM"} {
		if !knownColumn(name) || defaultHeader(name) != header {
			t.Errorf("%s: known=%v header=%q, want %q", name, knownColumn(name), defaultHeader(name), header)
		}
	}
}
