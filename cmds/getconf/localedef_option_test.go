package getconfcmd

import (
	"strings"
	"testing"
)

// POSIX2_LOCALEDEF is not part of the product's conformance claim (the
// localedef utility ships, the option is not claimed), so getconf must not
// advertise it. XCU getconf: a valid system_var that is undefined on the
// system is written as "undefined" and a newline, and that is not an error.
func TestLocaledefOptionIsUndefined(t *testing.T) {
	for _, name := range []string{"POSIX2_LOCALEDEF", "_POSIX2_LOCALEDEF"} {
		out, errOut, code := runCmd(t, name)
		if code != 0 || out != undefined || errOut != "" {
			t.Errorf("getconf %s = %q, stderr %q, exit %d; want %q, empty stderr, exit 0",
				name, out, errOut, code, undefined)
		}
	}
}

// The name stays known: getconf -a lists it with the undefined value.
func TestLocaledefOptionListedAsUndefined(t *testing.T) {
	out, _, code := runCmd(t, "-a")
	if code != 0 {
		t.Fatalf("getconf -a: exit %d", code)
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "_POSIX2_LOCALEDEF" {
			if f[1] != undefined {
				t.Errorf("getconf -a: _POSIX2_LOCALEDEF = %q, want %q", f[1], undefined)
			}
			return
		}
	}
	t.Errorf("getconf -a does not list _POSIX2_LOCALEDEF")
}
