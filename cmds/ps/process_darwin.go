//go:build darwin

package pscmd

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The macOS source reads the kernel's kinfo_proc table (sysctl kern.proc.all)
// once per run and argv from kern.procargs2, all without cgo. CPU time,
// virtual size and wait channel are not in kinfo_proc on macOS, so those
// fields stay unknown and print "-" rather than an invented value.
func prepareProcessSource() (func(*process) bool, error) {
	table, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	byPID := make(map[int]*unix.KinfoProc, len(table))
	for i := range table {
		byPID[int(table[i].Proc.P_pid)] = &table[i]
	}
	ttys := darwinTTYNames()
	return func(p *process) bool {
		k, ok := byPID[p.pid]
		if !ok {
			return false
		}
		fillFromKinfo(p, k, ttys)
		return true
	}, nil
}

func enrich(p *process) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", p.pid)
	if err != nil || k == nil || int(k.Proc.P_pid) != p.pid {
		return false
	}
	fillFromKinfo(p, k, darwinTTYNames())
	return true
}

func fillFromKinfo(p *process, k *unix.KinfoProc, ttys map[int32]string) {
	p.ppid = int(k.Eproc.Ppid)
	p.pgid, p.pgidKnown = int(k.Eproc.Pgid), true
	if sid, err := unix.Getsid(p.pid); err == nil {
		p.sid = sid
	}
	p.ruid, p.euid = int(k.Eproc.Pcred.P_ruid), int(k.Eproc.Ucred.Uid)
	p.rgid = int(k.Eproc.Pcred.P_rgid)
	p.egid = p.rgid
	if k.Eproc.Ucred.Ngroups > 0 {
		p.egid = int(k.Eproc.Ucred.Groups[0])
	}
	p.nice, p.niceKnown = int(k.Proc.P_nice), true
	p.priority, p.priorityKnown = int(k.Proc.P_priority), true
	p.flags, p.flagsKnown = uint64(uint32(k.Proc.P_flag)), true
	p.state = darwinState(k.Proc.P_stat)
	if tv := k.Proc.P_starttime; tv.Sec != 0 {
		p.start = time.Unix(tv.Sec, int64(tv.Usec)*1000)
	}
	if k.Eproc.Tdev != -1 {
		p.tty = ttys[k.Eproc.Tdev]
	}
	comm := k.Proc.P_comm[:]
	if i := bytes.IndexByte(comm, 0); i >= 0 {
		comm = comm[:i]
	}
	p.command, p.args = string(comm), string(comm)
	if argv, ok := darwinArgv(p.pid); ok {
		p.command = argv[0]
		p.args = strings.Join(argv, " ")
		p.argvKnown = true
	}
}

// darwinState maps the BSD p_stat codes (SIDL, SRUN, SSLEEP, SSTOP, SZOMB).
func darwinState(stat int8) string {
	switch stat {
	case 1:
		return "I"
	case 2:
		return "R"
	case 3:
		return "S"
	case 4:
		return "T"
	case 5:
		return "Z"
	}
	return ""
}

// darwinArgv parses kern.procargs2: a native int argc, the executable path,
// NUL padding, then argc NUL-terminated arguments. The kernel returns it only
// for processes the caller may inspect; other processes keep p_comm.
func darwinArgv(pid int) ([]string, bool) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return nil, false
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	rest := raw[4:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 || argc <= 0 {
		return nil, false
	}
	rest = rest[i:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	argv := make([]string, 0, argc)
	for len(argv) < argc && len(rest) > 0 {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			argv = append(argv, string(rest))
			break
		}
		argv = append(argv, string(rest[:j]))
		rest = rest[j+1:]
	}
	if len(argv) == 0 {
		return nil, false
	}
	return argv, true
}

// darwinTTYNames maps a terminal device number to its /dev name (ttys003,
// console), the spelling macOS ps prints.
func darwinTTYNames() map[int32]string {
	names := map[int32]string{}
	for _, pattern := range []string{"/dev/tty*", "/dev/console"} {
		matches, _ := filepath.Glob(pattern)
		for _, path := range matches {
			fi, err := os.Stat(path)
			if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
				continue
			}
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				names[st.Rdev] = filepath.Base(path)
			}
		}
	}
	return names
}

func enrichWithReader(p *process, _ func(string) ([]byte, error)) bool { return enrich(p) }

func currentUID() int { return os.Geteuid() }
func currentTTY() string {
	p := process{pid: os.Getpid()}
	_ = enrich(&p)
	return p.tty
}
