package pscmd

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processes ignores withEnv: the snapshot API exposes no environment block,
// so the BSD e option prints the command alone on Windows.
func (liveProcessSource) processes(_ bool) ([]process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("create Windows process snapshot: %w. Retry ps", err)
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var procs []process
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		p := process{
			pid: int(entry.ProcessID), ppid: int(entry.ParentProcessID),
			ruid: -1, euid: -1, rgid: -1, egid: -1,
			command: windows.UTF16ToString(entry.ExeFile[:]),
			args:    "-", ttyUnknown: true,
		}
		if p.command == "" {
			p.command = "-"
		}
		fillWindowsDetails(&p, entry.ProcessID)
		procs = append(procs, p)
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, fmt.Errorf("read Windows process snapshot: %w. Retry ps", err)
	}
	return procs, nil
}

func fillWindowsDetails(p *process, pid uint32) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)

	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) == nil {
		p.start = time.Unix(0, created.Nanoseconds())
		// Kernel and user FILETIMEs are durations in 100 ns units.
		kernelTicks := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)
		userTicks := uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
		p.cpu = time.Duration(kernelTicks+userTicks) * 100
		p.cpuKnown = true
	}

	var token windows.Token
	if windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token) != nil {
		return
	}
	defer token.Close()
	if owner, err := token.GetTokenUser(); err == nil {
		p.ownerSID = owner.User.Sid.String()
	}
}

func enrichWithReader(*process, func(string) ([]byte, error)) bool { return false }
func currentUID() int                                              { return -1 }
func currentTTY() string                                           { return "" }
