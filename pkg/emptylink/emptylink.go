// Package emptylink lets the utilities create and read a symbolic link
// whose contents are the empty string on a host whose kernel refuses to
// store one.
//
// POSIX.1-2016 requires `ln -s "" name` to work: ln -s acts as
// symlink(source_file, target), symlink() treats path1 only as a string and
// does not validate it, and its [ENOENT] applies to path2. Pathname
// resolution (XBD 4.13) then says an empty symbolic link either fails with
// [ENOENT] or resolves to the directory containing the link. Linux refuses
// symlink("", path) with ENOENT before any file system code runs; macOS and
// the BSDs store the empty link.
//
// Where the host refuses, Symlink creates a real symbolic link to StandIn, a
// path that does not exist, so resolving through the link fails with ENOENT:
// the first of the two outcomes the standard allows, with no help from the
// utility doing the resolving. Readlink reports such a link as empty, so the
// utilities that show or copy link contents (ls -l, stat, readlink, file,
// cp, mv, pax) see what was asked for.
//
// Limit: a program outside these utilities sees a dangling link to StandIn.
// A link deliberately made to StandIn is indistinguishable from an empty one.
package emptylink

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// StandIn is the link contents that stand for the empty string on a host
// that cannot store an empty symbolic link. /nonexistent is the directory
// that by long convention is never created (the home of the nobody account
// on Debian-family systems), so the path does not resolve.
const StandIn = "/nonexistent/empty-symlink"

// osSymlink is os.Symlink, replaced in tests to stand for a host that
// refuses an empty target.
var osSymlink = os.Symlink

// Symlink is os.Symlink, except that an empty target the host refuses is
// stored as StandIn. Every other target, and every other failure, is the
// host's own answer.
func Symlink(target, link string) error {
	err := osSymlink(target, link)
	if err == nil || target != "" || link == "" || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// ENOENT has two causes here: the host refuses the empty target, or the
	// link's own directory is missing. Only the first is ours to handle.
	if _, statErr := os.Stat(filepath.Dir(link)); statErr != nil {
		return err
	}
	if standErr := osSymlink(StandIn, link); standErr != nil {
		return standErr
	}
	return nil
}

// Readlink is os.Readlink, except that the stand-in reads as the empty
// string.
func Readlink(name string) (string, error) {
	target, err := os.Readlink(name)
	if err == nil && target == StandIn {
		return "", nil
	}
	return target, err
}

// Through reports whether resolving path passes through an empty symbolic
// link: a component before the last one is a symbolic link whose contents
// are empty (or the stand-in). A utility calls it after resolution failed,
// to tell this failure from an ordinary missing file: XBD 4.13 makes it a
// pathname resolution error, which a utility reports as a diagnostic and a
// non-zero exit status.
func Through(path string) bool {
	clean := filepath.Clean(path)
	for i := 1; i < len(clean); i++ {
		if !os.IsPathSeparator(clean[i]) {
			continue
		}
		prefix := clean[:i]
		info, err := os.Lstat(prefix)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if target, err := Readlink(prefix); err == nil && target == "" {
			return true
		}
	}
	return false
}
