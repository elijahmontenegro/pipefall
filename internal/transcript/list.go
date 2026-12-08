package transcript

import (
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// List writes one line for each of the newest limit sessions: its id, when
// it was last written, its size, its project and its title.
//
//	<id, 22 wide>  <yyyy-mm-dd hh:mm>  <KiB, 8 wide>K  <project, 26 wide>  <title>
//
// The time is the file's, in local time, since that is what the list is
// sorted by. The title is the session's own, else its first prompt, cut to
// 58 runes.
func List(project string, all bool, limit int, stdout, stderr io.Writer) int {
	found := logs.FindSessions(project, all)
	found = found[:head(len(found), limit)]
	if len(found) == 0 {
		return noSessions(stderr)
	}
	for _, l := range found {
		st, err := os.Stat(l.Path)
		if err != nil {
			continue
		}
		s := logs.Scan(l.Path, false)
		title := s.Title
		if title == "" {
			title = "(untitled)"
			if s.Prompt != "" {
				title = text.Squeeze(s.Prompt)
			}
		}
		ident := l.Stem()
		if text.Len(ident) > 22 {
			ident = text.Head(ident, 21) + "\U00002026"
		}
		kib := int64(math.RoundToEven(float64(st.Size()) / 1024))
		fmt.Fprintf(stdout, "%s  %s  %sK  %s  %s\n",
			text.PadRight(ident, 22),
			localMinute(st).Format("2006-01-02 15:04"),
			text.PadLeft(text.Commas(kib), 8),
			text.PadRight(text.Head(l.Project(), 26), 26),
			text.Shorten(title, 58))
	}
	return 0
}

// localMinute is when a file was last written, in local time, its seconds
// rounded to the microsecond, half to even,
// so that a time a hair before a minute shows the minute it rounds to.
func localMinute(st os.FileInfo) time.Time {
	t := st.ModTime()
	secs := float64(t.Unix()) + float64(t.Nanosecond())*1e-9
	whole, frac := math.Modf(secs)
	us := math.RoundToEven(frac * 1e6)
	if us >= 1e6 {
		whole++
		us -= 1e6
	}
	return time.Unix(int64(whole), int64(us)*1000).Local()
}
