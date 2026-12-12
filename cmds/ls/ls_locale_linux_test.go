//go:build linux

package lscmd

import (
	"errors"
	"testing"

	"github.com/qiangli/coreutils/internal/localetest"
	corectype "github.com/qiangli/coreutils/pkg/ctype"
)

func TestLsQuestionMarkUsesGermanSingleByteCType(t *testing.T) {
	dir := t.TempDir()
	name := "\xe4"
	write(t, dir, name, "")
	open := func(localeName string) (ctypeProvider, error) {
		p, err := corectype.Open(localeName)
		if localeName == localetest.GermanLatin1 && errors.Is(err, corectype.ErrMissingLocale) {
			localetest.SkipMissingGermanLatin1(t)
		}
		return p, err
	}
	out, errOut, code := runLsLocale(t, dir,
		[]string{"LC_COLLATE=C", "LC_CTYPE=" + localetest.GermanLatin1},
		noLsCollator, open, "-1q", "--sort=none")
	if code != 0 || errOut != "" || out != name+"\n" {
		t.Fatalf("ls -q Latin-1 = (%q, %q, %d), want raw printable byte", out, errOut, code)
	}
}
