//go:build !windows

package pscmd

// Process enumeration is provided by github.com/tklauser/ps (BSD-3-Clause).
import portableps "github.com/tklauser/ps"

func (liveProcessSource) processes(withEnv bool) ([]process, error) {
	enrichProcess, err := prepareProcessSource(withEnv)
	if err != nil {
		return nil, err
	}
	base, err := portableps.Processes()
	if err != nil {
		return nil, err
	}
	procs := make([]process, 0, len(base))
	for _, p := range base {
		q := process{pid: p.PID(), ppid: p.PPID(), ruid: -1, euid: -1, rgid: -1, egid: -1, command: p.Command()}
		if !enrichProcess(&q) {
			continue
		}
		procs = append(procs, q)
	}
	return procs, nil
}
