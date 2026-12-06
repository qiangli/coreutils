// Package reldate parses the GNU date-string relative items shared by the
// -d options of date(1) and touch(1): the keywords now, today, yesterday and
// tomorrow, and counted units such as "+2 hours", "3 days ago" or
// "1 hour 30 minutes ago". Both -d options are GNU extensions; nothing here
// is reached from a POSIX-defined operand.
//
// Moved from cmds/touch so date -d accepts the same forms. As in GNU
// parse-datetime, "yesterday" and "tomorrow" are "-1 day" and "+1 day" and
// keep the time of day; touch applies its own midnight rule on top.
package reldate

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// ErrBadDate reports a string that is not a relative date.
var ErrBadDate = errors.New("invalid date format")

// relUnits maps the unit words GNU's parse-datetime accepts to a multiplier
// pair: a duration (for sub-day units) or a months/days count, since calendar
// months and years are not fixed-length.
var relUnits = map[string]struct {
	d      time.Duration
	months int
	days   int
}{
	"sec": {d: time.Second}, "secs": {d: time.Second},
	"second": {d: time.Second}, "seconds": {d: time.Second},
	"min": {d: time.Minute}, "mins": {d: time.Minute},
	"minute": {d: time.Minute}, "minutes": {d: time.Minute},
	"hour": {d: time.Hour}, "hours": {d: time.Hour},
	"day": {days: 1}, "days": {days: 1},
	"week": {days: 7}, "weeks": {days: 7}, "fortnight": {days: 14},
	"month": {months: 1}, "months": {months: 1},
	"year": {months: 12}, "years": {months: 12},
}

// Parse handles keyword and relative-item date strings such as
// "now", "tomorrow", "+1 week", "2 days ago", or "1 hour 30 minutes ago".
func Parse(s string, now time.Time) (time.Time, error) {
	fields := strings.Fields(strings.ToLower(s))
	if len(fields) == 0 {
		return time.Time{}, ErrBadDate
	}
	sign := 1
	if fields[len(fields)-1] == "ago" {
		sign = -1
		fields = fields[:len(fields)-1]
	}

	t := now
	matched := false
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch f {
		case "now", "today":
			matched = true
			continue
		case "yesterday":
			t, matched = t.AddDate(0, 0, -1), true
			continue
		case "tomorrow":
			t, matched = t.AddDate(0, 0, 1), true
			continue
		}

		// A relative item: an optional count, then a unit word. GNU allows the
		// count to be attached ("+2days"), separate ("+2 days"), or absent
		// ("next day" is not supported; a bare unit means one).
		num, unit := splitCount(f)
		if unit == "" {
			if i+1 >= len(fields) {
				return time.Time{}, ErrBadDate
			}
			i++
			unit = fields[i]
		}
		u, ok := relUnits[unit]
		if !ok {
			return time.Time{}, ErrBadDate
		}
		n := sign * num
		switch {
		case u.months != 0:
			t = t.AddDate(0, n*u.months, 0)
		case u.days != 0:
			t = t.AddDate(0, 0, n*u.days)
		default:
			t = t.Add(time.Duration(n) * u.d)
		}
		matched = true
	}
	if !matched {
		return time.Time{}, ErrBadDate
	}
	return t, nil
}

// splitCount peels a leading signed integer off a field, returning the count
// and whatever unit text was attached. A field that is only a number yields an
// empty unit, telling the caller to consume the next field.
func splitCount(f string) (num int, unit string) {
	i := 0
	if i < len(f) && (f[i] == '+' || f[i] == '-') {
		i++
	}
	start := i
	for i < len(f) && f[i] >= '0' && f[i] <= '9' {
		i++
	}
	if i == start {
		return 1, f // no digits: a bare unit word means one of it
	}
	n, err := strconv.Atoi(f[:i])
	if err != nil {
		return 0, f
	}
	return n, f[i:]
}
