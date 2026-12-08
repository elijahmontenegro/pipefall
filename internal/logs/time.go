package logs

import (
	"strings"
	"time"
)

// layouts are the forms a timestamp takes: Claude Code writes UTC with a Z,
// a claude.ai export may write an offset, and either may give a fraction of
// a second or none. A form without an offset is read as UTC.
var layouts = []string{
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999Z0700",
	"2006-01-02T15:04:05.999999999Z07",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04",
	"2006-01-02",
}

// Time reads a record's timestamp, and reports whether it could. Every
// timestamp read is a moment, whether it was written with an offset or
// without, so a log that mixes the two still orders and subtracts.
func Time(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 10 && s[10] == ' ' {
		s = s[:10] + "T" + s[11:]
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
