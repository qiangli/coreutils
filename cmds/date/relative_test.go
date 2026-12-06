package datecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDateRelativeItems covers the GNU "relative items in date strings"
// accepted by -d (GNU coreutils manual, Date input formats). Expected values
// follow GNU parse-datetime: "yesterday"/"tomorrow" are -1/+1 day and keep
// the time of day; "ago" negates the preceding items.
func TestDateRelativeItems(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	cases := []struct{ in, want string }{
		{"6 hours ago", "2026-12-06 06:30:00"},
		{"now", "2026-12-06 12:30:00"},
		{"today", "2026-12-06 12:30:00"},
		{"yesterday", "2026-12-05 12:30:00"},
		{"tomorrow", "2026-12-07 12:30:00"},
		{"+2 days", "2026-12-08 12:30:00"},
		{"+2days", "2026-12-08 12:30:00"},
		{"-1 hour", "2026-12-06 11:30:00"},
		{"1 hour 30 minutes ago", "2026-12-06 11:00:00"},
		{"90 seconds", "2026-12-06 12:31:30"},
		{"2 weeks", "2026-12-20 12:30:00"},
		{"fortnight ago", "2026-11-22 12:30:00"},
		{"-1 month", "2026-11-06 12:30:00"},
		{"1 year ago", "2025-12-06 12:30:00"},
		{"  3 Days Ago  ", "2026-12-03 12:30:00"},
	}
	for _, tc := range cases {
		out, errOut, code := runToolClock(t, nil, now, nil, "-u", "-d", tc.in, "+%Y-%m-%d %H:%M:%S")
		if code != 0 || strings.TrimSpace(out) != tc.want {
			t.Errorf("date -u -d %q = %q (stderr %q, exit %d), want %q", tc.in, out, errOut, code, tc.want)
		}
	}
}

// Relative items count from now in the TZ-selected zone.
func TestDateRelativeItemsInZone(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	out, errOut, code := runToolClock(t, []string{"TZ=PST8"}, now, nil, "-d", "6 hours ago", "+%Y-%m-%d %H:%M:%S %Z")
	if code != 0 || out != "2026-12-05 22:30:00 PST\n" {
		t.Fatalf("got %q (stderr %q, exit %d)", out, errOut, code)
	}
}

func TestDateRelativeInvalidNamesForms(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	for _, in := range []string{"6 parsecs ago", "ago", "6", "next blursday"} {
		_, errOut, code := runToolClock(t, nil, now, nil, "-u", "-d", in)
		if code != 1 || !strings.Contains(errOut, `"6 hours ago"`) {
			t.Errorf("date -d %q: exit %d, stderr %q; want exit 1 naming relative items", in, code, errOut)
		}
	}
}

func TestDateFileRelativeLines(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	f := filepath.Join(t.TempDir(), "dates")
	if err := os.WriteFile(f, []byte("2 hours ago\n@0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runToolClock(t, nil, now, nil, "-u", "-f", f, "+%Y-%m-%d %H:%M:%S")
	if code != 0 || out != "2026-12-06 10:30:00\n1970-01-01 00:00:00\n" {
		t.Fatalf("got %q (stderr %q, exit %d)", out, errOut, code)
	}
}
