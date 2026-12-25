// Package destguard holds the checks mv, cp, ln and install make before they
// replace an existing destination, so that no file is lost without an error.
package destguard

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// SourceReaches reports whether src, followed through symbolic links, ends at
// the directory entry dst. Replacing dst would then destroy the content src
// refers to. Another hard link to the same file does not count: its content
// survives under the other name.
func SourceReaches(src, dst string) bool {
	di, err := os.Lstat(dst)
	if err != nil {
		return false
	}
	si, err := os.Stat(src)
	if err != nil || !os.SameFile(si, di) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return true // the same file; the entry is unknown, so keep it
	}
	rp, err1 := os.Stat(filepath.Dir(resolved))
	dp, err2 := os.Stat(filepath.Dir(dst))
	if err1 != nil || err2 != nil {
		return true
	}
	return os.SameFile(rp, dp) && sameName(resolved, dst)
}

// Created records the destinations one invocation has made. The zero value is
// ready to use.
type Created struct{ entries []entry }

type entry struct {
	path      string
	info, src os.FileInfo
}

// Add records that path now holds what was made from src.
func (c *Created) Add(path string, src os.FileInfo) {
	if info, err := os.Lstat(path); err == nil {
		c.entries = append(c.entries, entry{path, info, src})
	}
}

// Find reports whether this invocation made the entry at path, and from which
// source. Identity is compared as well as the name, because "a" and "A" are
// one entry on a case-insensitive file system and two on others.
func (c *Created) Find(path string) (src os.FileInfo, made bool) {
	if len(c.entries) == 0 {
		return nil, false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, false
	}
	for i := len(c.entries) - 1; i >= 0; i-- {
		if e := c.entries[i]; os.SameFile(e.info, info) && sameName(e.path, path) {
			return e.src, true
		}
	}
	return nil, false
}

func sameName(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(filepath.Base(a)), norm.NFC.String(filepath.Base(b)))
}
