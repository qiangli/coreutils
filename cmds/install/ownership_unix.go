//go:build unix

package installcmd

import (
	"os"
	"syscall"
)

const supportsOwnership = true

func (in *installer) attributesMatch(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode() != in.mode {
		return false
	}
	stat := info.Sys().(*syscall.Stat_t)
	return (in.uid == -1 || uint32(in.uid) == stat.Uid) &&
		(in.gid == -1 || uint32(in.gid) == stat.Gid)
}
