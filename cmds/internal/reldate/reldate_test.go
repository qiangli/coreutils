package reldate

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Time
	}{
		{"6 hours ago", now.Add(-6 * time.Hour)},
		{"yesterday", now.AddDate(0, 0, -1)},
		{"tomorrow", now.AddDate(0, 0, 1)},
		{"+1 week", now.AddDate(0, 0, 7)},
		{"1 hour 30 minutes ago", now.Add(-90 * time.Minute)},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in, now)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("Parse(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{"", "ago", "6", "6 parsecs"} {
		if _, err := Parse(in, now); err != ErrBadDate {
			t.Errorf("Parse(%q) err = %v, want ErrBadDate", in, err)
		}
	}
}
