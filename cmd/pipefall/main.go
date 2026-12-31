// Command pipefall keeps Claude Code work going when a context window fills:
// each new agent of a charge starts with its handover, and a session or an agent
// that was compacted gets its restore.
//
//	pipefall handover --part K --parts N   the SubagentStart hook: one part of a handover
//	pipefall restore prepare               the PreCompact hook: render the record to put back
//	pipefall restore ask                   the other PreCompact hook: what to ask of the summary
//	pipefall restore --part K --parts N    the SessionStart hook after a compaction: one part of it
//	pipefall next CHARGE                   what a charge's next agent will be given
//	pipefall check [ID]                    whether an agent's handover, or its or a session's
//	                                       last restore, went in as it should (the newest
//	                                       agent's, with no ID)
//	pipefall transcript [SESSION ...]      render a session as a readable document
//	pipefall upkeep                        the SessionStart hook at a session's start
//	pipefall tell                          the hook with every message, and before Claude starts an
//	                                       agent or messages one: a session that is running twice,
//	                                       and who else of a charge is at work
//	pipefall install [--exact]             install pipefall's own copy, from this binary
//	pipefall update                        update the own copy now
//	pipefall uninstall                     take out everything pipefall put in
//	pipefall status [PROJECT]              which registration does the work, and why
//	pipefall hooks [--managed]             the hook entries, as JSON: yours, or an organisation's
//	pipefall version                       the version, commit, Go release and platform
//
// `update --auto` is the daily check the upkeep starts, detached; `switch`
// is how an update hands over between versions of the own copy. With no
// command it does nothing and exits 0, so a hook that runs it bare never
// blocks anything. It never exits 2, which a hook's exit status means to
// Claude Code as "block": a panic is recovered and reported, and the hook
// exits 0. One that nothing can recover from, as where the memory is full, ends
// the program with a signal instead. Only on Windows is it still a 2.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/check"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/next"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/register"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/tell"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

func main() {
	debug.SetTraceback("crash")
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run dispatches one invocation and returns its exit status.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (status int) {
	if len(args) == 0 {
		return 0
	}
	name, rest := args[0], args[1:]
	ended := func() {} // notes how a hook run ended, while its version is on trial
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("pipefall %s: %v\n%s", name, r, debug.Stack())
			health.Fault(err)
			fmt.Fprint(stderr, err)
			status = 1
		}
		ended()
	}()
	switch name {
	case "tell":
		ended = health.WatchFaults(name)
		return tell.Main(stdin, stdout)
	case "handover", "restore":
		command := name
		if len(rest) > 0 && rest[0] == "prepare" {
			command = health.Render
		}
		ended = health.Watch(command)
		return carry.Main(rest, stdin, stdout)
	case "upkeep":
		ended = health.Watch("upkeep")
		return register.Upkeep(stdin, stdout)
	case "next":
		return next.Main(rest, stdout, stderr)
	case "check":
		return check.Main(rest, stdout, stderr)
	case "install":
		return install(rest, stdout, stderr)
	case "update":
		return updateNow(rest, stdout, stderr)
	case "switch":
		return switchTo(rest, stderr)
	case "uninstall":
		if err := register.Uninstall(); err != nil {
			fmt.Fprintf(stderr, "pipefall uninstall: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "pipefall is uninstalled: its entries in %s, its skill in %s and %s are gone.\n",
			own.Settings(), own.Skills(), own.Dir())
		return 0
	case "status":
		project := ""
		if len(rest) > 0 {
			project = rest[0]
		} else {
			project, _ = os.Getwd()
		}
		return register.Status(project, stdout)
	case "hooks":
		return hooksJSON(rest, stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, release.String())
		return 0
	case "transcript":
		return transcript.Run(rest, stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "pipefall: unknown command %q\n\n%s", name, usage)
		return 1
	}
}

const usage = `usage: pipefall <command> [arguments]

commands:
  handover   the SubagentStart hook: one part of a charge's handover
  restore    the hooks that put a session's record back after it compacts
  tell       the hook that says when a session is running twice, and who else
             of a charge is at work
  next       what a charge's next agent will be given
  check      whether an agent started, or a restore went in, as it should
  install    install pipefall's own copy, its settings entries and its skill
             (--exact: this version, even over a newer one)
  update     update pipefall's own copy now, as Claude Code's update settings say
  uninstall  take out everything pipefall put in
  status     which registration does the work here, and why
  hooks      the hook entries, as JSON (--managed: for an organisation's
             managed settings)
  version    the version
`

const hooksUsage = `usage: pipefall hooks [--managed] [--charges NAME,...] [--command PATH]

The hook entries that run pipefall, as the "hooks" of a settings file.

  (none)       the entries its installed program keeps in your settings.json,
               for the charges there are
  --managed    the entries an administrator adds to managed settings, where
               hooks from people's own settings are locked
  --charges    the charges whose agents start with a handover (with --managed,
               by default it is looked for at every agent's start)
  --command    the program the entries run (with --managed, by default
               pipefall, found on the PATH)
`

// hooksJSON is `pipefall hooks`: the entries that run pipefall, as JSON.
func hooksJSON(args []string, stdout, stderr io.Writer) int {
	a, err := cli.ParseWith(args, []string{"charges", "command"}, []string{"managed"})
	if errors.Is(err, cli.ErrHelp) {
		fmt.Fprint(stdout, hooksUsage)
		return 0
	}
	if err != nil || len(a.Positional) > 0 {
		fmt.Fprint(stderr, hooksUsage)
		return 1
	}
	_, given := a.Options["charges"]
	var charges []string
	for _, name := range strings.Split(a.Options["charges"], ",") {
		if name = strings.TrimSpace(name); name != "" {
			charges = append(charges, name)
		}
	}
	if a.Flags["managed"] {
		command := a.Options["command"]
		if command == "" {
			command = "pipefall"
		}
		stdout.Write(hooks.Settings(hooks.Managed(command, charges)))
		return 0
	}
	if !given {
		project, _ := os.Getwd()
		charges = register.KnownCharges(project)
	}
	events, ok := register.Want(charges)
	if !ok {
		fmt.Fprintf(stderr, "pipefall hooks: pipefall's program isn't installed in %s\n", own.Dir())
		return 1
	}
	if command := a.Options["command"]; command != "" {
		events = hooks.For(command, charges)
	}
	stdout.Write(hooks.Settings(events))
	return 0
}

// install makes this binary pipefall's own copy, as the one-line installers
// do.

func install(args []string, stdout, stderr io.Writer) int {
	a, err := cli.ParseWith(args, nil, []string{"exact"})
	if err != nil || len(a.Positional) > 0 {
		fmt.Fprintf(stderr, "usage: pipefall install [--exact]\n")
		return 1
	}
	res, err := register.Install(own.Self(), release.Version, register.Directly, a.Flags["exact"])
	if err != nil {
		fmt.Fprintf(stderr, "pipefall install: %v\n", err)
		return 1
	}
	if res.Kept != "" {
		fmt.Fprintf(stdout, "pipefall %s is installed already: %s. It stays.\n", res.Version, res.Kept)
		return 0
	}
	fmt.Fprintf(stdout, "pipefall %s is installed: %s\n", res.Version, res.Binary)
	fmt.Fprintf(stdout, "its hooks are in %s\n", own.Settings())
	if res.SkillsError != nil {
		fmt.Fprintf(stdout, "its skill couldn't go in %s (%v); the text is in %s\n", own.Skills(), res.SkillsError, own.SkillText())
	} else {
		fmt.Fprintf(stdout, "its skill is in %s\n", own.Skills())
	}
	if res.Path != "" {
		fmt.Fprintln(stdout, res.Path)
	}
	return 0
}

// updateNow is `pipefall update`: a check now, even when automatic updates
// are off, unless DISABLE_UPDATES is set. With --auto it is the daily check
// the upkeep starts: silent, whatever happens.
func updateNow(args []string, stdout, stderr io.Writer) int {
	a, err := cli.ParseWith(args, []string{"project"}, []string{"auto"})
	if err != nil || len(a.Positional) > 0 {
		fmt.Fprintf(stderr, "usage: pipefall update\n")
		return 1
	}
	project := a.Options["project"]
	if project == "" {
		project, _ = os.Getwd()
	}
	if a.Flags["auto"] {
		update.Auto(project)
		return 0
	}
	if off := update.ReadPolicy(project).AllOff; off != "" {
		fmt.Fprintf(stderr, "pipefall update: updates are off here (%s)\n", off)
		return 1
	}
	outcome, err := update.Now(project)
	if err != nil {
		update.WriteLast(err.Error(), true)
		fmt.Fprintf(stderr, "pipefall update: %v\n", err)
		return 1
	}
	update.WriteLast(outcome, false)
	fmt.Fprintln(stdout, outcome)
	return 0
}

// switchTo is `pipefall switch`, run by the updater in a binary of the own
// copy: register.Switch.
func switchTo(args []string, stderr io.Writer) int {
	a, err := cli.ParseWith(args, []string{"from", "back-from", "why"}, nil)
	if err != nil || len(a.Positional) > 0 || a.Options["from"] != "" && a.Options["back-from"] != "" {
		fmt.Fprintf(stderr, "usage: pipefall switch [--from VERSION | --back-from VERSION --why TEXT]\n")
		return 1
	}
	if err := register.Switch(own.Self(), release.Version, a.Options["from"], a.Options["back-from"], a.Options["why"]); err != nil {
		fmt.Fprintf(stderr, "pipefall switch: %v\n", err)
		return 1
	}
	return 0
}
