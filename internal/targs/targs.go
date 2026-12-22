// Package targs reads the command line of `pipefall transcript`: session ids
// and paths, and the documented options, in any order.
//
// A long option is named in full: --last 3 or --last=3. Short options may be
// grouped as getopt groups them: -la is -l -a, and one that takes a value
// may end a group, its value attached or next: -lp NAME, -lpNAME. An option
// that takes a value takes the argument after it, - included, so -o - means
// the standard output; it refuses another option there, which is almost
// always a value left out. --since-gap takes the argument after it only when
// that is a number, so a session id after it stays a session id. After --,
// every argument is a session.
package targs

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The defaults, which the help states.
const (
	DefaultLimit         = 20
	DefaultSinceGap      = 7.0
	DefaultAround        = 2000
	FullCommandExchanges = 10
)

// Args are the command line's values.
type Args struct {
	Sessions    []string
	Project     string // "" when not given: the current folder
	AllProjects bool
	List        bool
	Tags        bool
	Limit       int
	Output      string // "" when not given; "-" is the standard output
	Name        string
	NoTools     bool
	Last        int     // 0 when not given: as many as Around's size holds
	SinceGap    float64 // days; 0 when not given
	// SinceGapBare says --since-gap was given with no number, so its days
	// are the default's.
	SinceGapBare bool
	Rungs        int
	NoSummaries  bool
	Verbose      bool
	Around       int
	Parts        int // 0: no limit
	FullCommands bool
}

// ErrHelp is returned for -h or --help.
var ErrHelp = errors.New("targs: help asked for")

// UsageError is a command line that cannot be read. The command prints it
// with a pointer to --help and exits 2.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

type kind uint8

const (
	flag   kind = iota // takes no value
	value              // takes a string
	number             // takes a whole number
	gap                // --since-gap: an optional number of days
)

type option struct {
	names   []string
	kind    kind
	metavar string
	// help is what the option does.
	help string
	set  func(a *Args, v string) error
}

func whole(dst *int) func(*Args, string) error {
	return func(_ *Args, v string) error {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("not a whole number: %q", v)
		}
		*dst = n
		return nil
	}
}

func options(a *Args) []option {
	on := func(dst *bool) func(*Args, string) error {
		return func(*Args, string) error { *dst = true; return nil }
	}
	text := func(dst *string) func(*Args, string) error {
		return func(_ *Args, v string) error { *dst = v; return nil }
	}
	return []option{
		{[]string{"-p", "--project"}, value, "PATH|NAME",
			"project working directory, or a fragment of its name (default: the current directory)",
			text(&a.Project)},
		{[]string{"-a", "--all-projects"}, flag, "", "search every project, not just this one", on(&a.AllProjects)},
		{[]string{"-l", "--list"}, flag, "", "list sessions and exit", on(&a.List)},
		{[]string{"--tags"}, flag, "",
			"census the XML-ish tags in the logs and exit, showing how each is treated (use -a to scan every project)",
			on(&a.Tags)},
		{[]string{"--limit"}, number, "N", fmt.Sprintf("rows for --list (default %d)", DefaultLimit), whole(&a.Limit)},
		{[]string{"-o", "--output"}, value, "DIR|FILE",
			"a directory to write into, or a full path to write exactly (default: ~/Documents); - prints the " +
				"document, and the whole record goes into pipefall's state folder, for a month",
			text(&a.Output)},
		{[]string{"-n", "--name"}, value, "NAME",
			"name the transcript yourself, in place of the session's own name. The session id and the .md keep their " +
				"places; use -o with a full path to choose the whole filename",
			text(&a.Name)},
		{[]string{"--no-tools"}, flag, "",
			"leave the tool calls and their outcomes out, so the document is the conversation alone. The header " +
				"counts them either way",
			on(&a.NoTools)},
		{[]string{"--last"}, number, "N",
			"keep the last N sessions verbatim and summarise the ones before them. A session id names a " +
				"super-session: the compactions inside it are the boundaries between the sessions it holds, and N " +
				"is counted across the whole document from the end backwards, crossing into the previous file when " +
				"one runs out (default: the newest work, which is the last one, or, for an agent of a charge, all that " +
				"its agents finished since one last went on from it; then the ones before, whole, as many as bring the " +
				"document to around --cap's lines)",
			whole(&a.Last)},
		{[]string{"--since-gap"}, gap, "DAYS",
			"treat a silence of DAYS or more (default 7) as a session boundary, so the cut can land there instead " +
				"of at the last compaction. Off unless asked: a long silence can mean the work was picked up again " +
				"as a new arc, or a task resumed mid-stride, and the log does not tell them apart",
			func(a *Args, v string) error {
				a.SinceGapBare = v == ""
				if v == "" {
					a.SinceGap = DefaultSinceGap
					return nil
				}
				days, err := strconv.ParseFloat(v, 64)
				if err != nil || days < 0 || days != days {
					return fmt.Errorf("not a number of days: %q", v)
				}
				a.SinceGap = days
				return nil
			}},
		{[]string{"--rungs"}, number, "N",
			"keep only the newest N compaction summaries behind the cut. The cut does not move; a long session " +
				"just accumulates one summary per compaction and they are three quarters of the document. The " +
				"newest few carry every standing constraint \U00002014 those are restated in nearly every summary " +
				"\U00002014 so what the older ones hold alone is transient working state. Says in the document how " +
				"many are gone",
			whole(&a.Rungs)},
		{[]string{"--no-summaries"}, flag, "",
			"make the same cut as the default but put nothing in the gap: the last sessions verbatim, and the " +
				"compaction summaries covering everything before them left out. The smallest mode there is, and " +
				"the only one where a span of the work has no account anywhere in the document",
			on(&a.NoSummaries)},
		{[]string{"--verbose"}, flag, "",
			"render every session in the file verbatim. The default keeps the last ones and replaces what came " +
				"before them with the compaction summaries written at the time",
			on(&a.Verbose)},
		{[]string{"--cap"}, number, "N",
			fmt.Sprintf("bring the document to around N lines: as many of the last sessions verbatim as come "+
				"nearest N, unless --last says how many, then as many of the older compaction summaries, never "+
				"leaving out the newest work, the first summary or a session's newest (default %d; 0 turns it off: "+
				"the newest work and every summary). What is left out is verbatim in the whole record written "+
				"beside the document", DefaultAround),
			whole(&a.Around)},
		{[]string{"--parts"}, number, "N",
			fmt.Sprintf("keep the document within N parts of at most %s UTF-16 units, cut between lines, as "+
				"pipefall's hooks put a transcript into a session: a line too long for a part is broken in two, "+
				"and when --cap is not enough, the oldest verbatim turns are left out, each run of them marked. "+
				"The whole record keeps everything (default 0: no limit)", "10,000"),
			whole(&a.Parts)},
		{[]string{"--full-commands"}, flag, "",
			fmt.Sprintf("render every shell command whole. By default the last %d exchanges keep theirs and "+
				"earlier calls show `Bash(\U00002026)` with the description that says what the call was for, since "+
				"an old command re-run answers about a repository that has moved on. --verbose implies this",
				FullCommandExchanges),
			on(&a.FullCommands)},
	}
}

// aliases are names an option also takes, which help does not show:
// --around is --cap's older name, and what was typed then still works.
var aliases = map[string]string{"--around": "--cap"}

// Parse reads argv. It returns ErrHelp for -h or --help, and a *UsageError
// for anything it cannot read.
func Parse(argv []string) (Args, error) {
	a := Args{Limit: DefaultLimit, Around: DefaultAround}
	byName := map[string]*option{}
	opts := options(&a)
	for i := range opts {
		for _, n := range opts[i].names {
			byName[n] = &opts[i]
		}
	}
	for alias, name := range aliases {
		byName[alias] = byName[name]
	}
	isOption := func(s string) bool {
		if s == "-h" || s == "--help" {
			return true
		}
		if strings.HasPrefix(s, "--") {
			name, _, _ := strings.Cut(s, "=")
			return byName[name] != nil
		}
		if len(s) < 2 || s[0] != '-' {
			return false
		}
		r, _ := utf8.DecodeRuneInString(s[1:])
		return r == 'h' || byName["-"+string(r)] != nil
	}
	// next is the argument after i, as an option's value.
	next := func(i *int, name string) (string, error) {
		if *i+1 >= len(argv) || isOption(argv[*i+1]) {
			return "", &UsageError{fmt.Sprintf("%s needs a value", name)}
		}
		*i++
		return argv[*i], nil
	}
	set := func(o *option, name, v string) error {
		if err := o.set(&a, v); err != nil {
			return &UsageError{fmt.Sprintf("%s: %v", name, err)}
		}
		return nil
	}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--":
			a.Sessions = append(a.Sessions, argv[i+1:]...)
			return a, nil
		case arg == "--help":
			return Args{}, ErrHelp
		case len(arg) < 2 || arg[0] != '-':
			a.Sessions = append(a.Sessions, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg, "=")
			o := byName[name]
			if o == nil {
				return Args{}, &UsageError{fmt.Sprintf("unknown option %s", arg)}
			}
			switch {
			case o.kind == flag:
				if hasVal {
					return Args{}, &UsageError{fmt.Sprintf("%s takes no value", name)}
				}
			case hasVal:
			case o.kind == gap:
				// The next argument is the number of days only if it is one.
				if i+1 < len(argv) {
					if _, err := strconv.ParseFloat(argv[i+1], 64); err == nil {
						i++
						val = argv[i]
					}
				}
			default:
				var err error
				if val, err = next(&i, name); err != nil {
					return Args{}, err
				}
			}
			if err := set(o, name, val); err != nil {
				return Args{}, err
			}
		default:
			// A group of short options. One that takes a value ends the
			// group: the rest of the group is its value, else the next
			// argument is.
			group := arg[1:]
			for len(group) > 0 {
				r, w := utf8.DecodeRuneInString(group)
				name := "-" + string(r)
				group = group[w:]
				if r == 'h' {
					return Args{}, ErrHelp
				}
				o := byName[name]
				if o == nil {
					return Args{}, &UsageError{fmt.Sprintf("unknown option %s", name)}
				}
				if o.kind == flag {
					o.set(&a, "")
					continue
				}
				val := strings.TrimPrefix(group, "=")
				if group == "" {
					var err error
					if val, err = next(&i, name); err != nil {
						return Args{}, err
					}
				}
				if err := set(o, name, val); err != nil {
					return Args{}, err
				}
				break
			}
		}
	}
	return a, nil
}

// Help says what the command does and lists the options.
var Help = help()

func help() string {
	var b strings.Builder
	b.WriteString("usage: pipefall transcript [options] [session ...]\n\n")
	b.WriteString("Render a Claude Code session JSONL as a readable transcript.\n\n")
	item(&b, "session", "session ids, unambiguous prefixes, or paths to .jsonl files. Several render oldest-first "+
		"as one continuous transcript, and a transcript pasted from one of the others is then elided as a "+
		"restatement (default: the most recent session in this project)")
	b.WriteString("\noptions:\n")
	item(&b, "-h, --help", "show this help and exit")
	var a Args
	for _, o := range options(&a) {
		head := strings.Join(o.names, ", ")
		switch o.kind {
		case value, number:
			head += " " + o.metavar
		case gap:
			head += " [" + o.metavar + "]"
		}
		item(&b, head, o.help)
	}
	return b.String()
}

// item writes one entry of the help: its head in the first 22 columns, or
// on a line of its own when longer, and its words wrapped beside it to 80.
func item(b *strings.Builder, head, words string) {
	const indent, width = 24, 80
	b.WriteString("  " + head)
	col := 2 + utf8.RuneCountInString(head)
	if col > indent-2 {
		b.WriteString("\n")
		col = 0
	}
	b.WriteString(strings.Repeat(" ", indent-col))
	col = indent
	first := true
	for _, w := range strings.Fields(words) {
		n := utf8.RuneCountInString(w)
		if !first && col+1+n > width {
			b.WriteString("\n" + strings.Repeat(" ", indent))
			col = indent
			first = true
		}
		if !first {
			b.WriteString(" ")
			col++
		}
		b.WriteString(w)
		col += n
		first = false
	}
	b.WriteString("\n")
}
