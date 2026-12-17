//go:build !windows

package lncmd

import "github.com/qiangli/coreutils/pkg/emptylink"

// createSymlink is symlink(2): the link content is the operand exactly as
// spelled, and there is no privilege gate to fall back from. An empty
// operand the host refuses to store (Linux) goes through emptylink, because
// POSIX does not let ln -s "" fail.
func createSymlink(linkTarget, destPath, _ string) error {
	return emptylink.Symlink(linkTarget, destPath)
}
