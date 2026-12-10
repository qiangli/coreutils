//go:build !linux && !darwin && !windows

package pscmd

import "fmt"

func prepareProcessSource(bool) (func(*process) bool, error) {
	return nil, fmt.Errorf("live process inspection is unavailable on this platform. Run ps on Linux, macOS, or Windows")
}
func enrich(*process) bool                                         { return false }
func enrichWithReader(*process, func(string) ([]byte, error)) bool { return false }
func currentUID() int                                              { return -1 }
func currentTTY() string                                           { return "" }
