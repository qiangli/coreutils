//go:build linux

// Package localetest contains host locale preconditions for tests.
package localetest

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// GermanLatin1 is the glibc locale used by the single-byte tests.
const GermanLatin1 = "de_DE.ISO-8859-1"

// SkipMissingGermanLatin1 checks the host inventory after a locale lookup
// indicates missing data. Older glibc versions can leave errno unset on a
// cached lookup failure, including for an installed locale with a bad codeset.
func SkipMissingGermanLatin1(t *testing.T) {
	t.Helper()
	// locale -a lists the default directories and archive, so it cannot
	// establish absence from a custom search path.
	if os.Getenv("LOCPATH") != "" {
		return
	}
	cmd := exec.Command("locale", "-a")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("cannot check installed locales with locale -a: %v", err)
	}
	normalize := func(name string) string {
		return strings.ReplaceAll(strings.ToLower(name), "-", "")
	}
	for _, name := range strings.Fields(string(out)) {
		if normalize(name) == normalize(GermanLatin1) {
			return
		}
	}
	t.Skipf("locale %q data is not installed; install the locales package or generate it with localedef -i de_DE -f ISO-8859-1 %s", GermanLatin1, GermanLatin1)
}
