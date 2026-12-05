package pytext

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// isoTimestamps match the ISO 8601 forms Python's datetime.fromisoformat
// reads with a time zone, extended then basic: a date, one separator, a time
// to the hour, minute, second or fraction, and Z or a numeric offset.
var isoTimestamps = []*regexp.Regexp{
	regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2}).(\d{2})(?::(\d{2})(?::(\d{2})(?:[.,](\d+))?)?)?` + isoOffset),
	regexp.MustCompile(`^(\d{4})(\d{2})(\d{2}).(\d{2})(?:(\d{2})(?:(\d{2})(?:[.,](\d+))?)?)?` + isoOffset),
}

const isoOffset = `(Z|[+-]\d{2}(?::?\d{2}(?::?\d{2}(?:\.\d{1,6})?)?)?)$`

// FromISOFormat is Python's datetime.fromisoformat for a timestamp with a
// time zone, returned as a UTC instant to the microsecond. A value that is
// not such a timestamp, has no time zone or names an impossible date or time
// is not ok.
func FromISOFormat(value string) (time.Time, bool) {
	var m []string
	for _, re := range isoTimestamps {
		if m = re.FindStringSubmatch(value); m != nil {
			break
		}
	}
	if m == nil {
		return time.Time{}, false
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	nanos := 0
	if frac := m[7]; frac != "" {
		frac = (frac + "000000000")[:9]
		nanos = num(frac)
		nanos -= nanos % 1000 // Python keeps microseconds
	}
	offset := 0
	if tz := m[8]; tz != "Z" {
		digits := strings.ReplaceAll(tz[1:], ":", "")
		secs := num(digits[:2]) * 3600
		if len(digits) >= 4 {
			secs += num(digits[2:4]) * 60
		}
		if len(digits) >= 6 {
			secs += num(digits[4:6])
		}
		if secs >= 24*3600 {
			return time.Time{}, false
		}
		if tz[0] == '-' {
			secs = -secs
		}
		offset = secs
	}
	year, month, day := num(m[1]), num(m[2]), num(m[3])
	hour, minute, second := num(m[4]), num(m[5]), num(m[6])
	if month < 1 || month > 12 || day < 1 || hour > 23 || minute > 59 || second > 59 || year < 1 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, nanos, time.FixedZone("", offset))
	if t.Day() != day {
		return time.Time{}, false
	}
	return t.UTC(), true
}
