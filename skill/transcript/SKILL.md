---
name: transcript
description: Render a Claude Code session's log as a readable transcript with pipefall's own renderer - prompts, replies, tool calls and their outcomes - with the session's compaction summaries standing in for what came before its last stretch, and the whole record written beside it. Use when the user wants to read back, search, share or hand on an earlier session, or asks what happened in one, and when a transcript says to render `transcript <id> ...` for more of it.
---

# Transcript: a session you can read

Claude Code writes every session as a log of JSON records under
`~/.claude/projects/`. `transcript` renders one as a transcript a person or an
agent can read: what was asked, what was said, what was done and what failed, in
order. It is the renderer pipefall itself uses for a charge's handover and for the
restore it puts back after a session or a subagent is compacted, so a transcript made
here reads the same as those.

Run it through pipefall's installed program. The commands below are written for
Bash; in PowerShell, start each with `& `.

```
"${PIPEFALL}" transcript --help
```

A transcript names the command as `transcript ...` where it tells you how to
render more: run that as `"${PIPEFALL}" transcript ...`.

## Choosing what to render

- With no session named, the newest session of the project you are in.
- A session by its id, the start of its id, or the path of its `.jsonl`. A
  subagent by its `agent-...` id the same way, whichever session started it. An
  agent of a charge renders with the charge's agents that ended before it, as the
  agent after it was given them. Several render as one transcript, oldest first,
  just those named.
- `-p NAME` (`--project`) looks in another project: its folder, or a fragment of
  its name. `-a` (`--all-projects`) looks in every project.
- A claude.ai conversation exported as `.jsonl` (in `~/Downloads`, or the folder
  `CLAUDE_EXPORTS` names) renders by its file name.

To find one:

```
"${PIPEFALL}" transcript -l
"${PIPEFALL}" transcript -l --limit 50 -a
```

`-l` (`--list`) lists the sessions, newest first, `--limit N` of them (default
20). `--tags` counts the tags a project's logs carry and says how each is treated.

## What it writes

Two files, by default into `~/Documents`, named for the session's title and the
start of its id:

- **the transcript**, `<title>_<id>_transcript.md`: a preamble on what it is and how
  to read it, a header for each session, then the session itself;
- **the whole record**, `<title>_<id>_transcript_all.md`: every stretch word for
  word, no summary standing in, the place to search for anything the transcript
  leaves out.

`-o FOLDER/` (`--output`) writes them into a folder, `-o FILE` names the
transcript exactly, and `-o -` prints the transcript instead; its whole record then
goes into pipefall's state folder, which keeps it for 30 days, and the transcript
says where. `-n NAME` (`--name`) names it in place of the session's title. What it
did is said on stderr: what it left out or cut, and where it wrote.

## The transcript

A long session compacts many times. The default keeps the last stretch, since the
last compaction, word for word, then the stretches before it, whole, newest first,
as many as bring the transcript to around 2,000 lines. For an agent of a charge,
everything its agents finished since one of them last started or was compacted is
kept first, word for word: more than one agent's work when several ran side by
side. In front come the session's own compaction summaries of what is older,
oldest first, under `### N of M`: what the session itself wrote down as it went.
Each session has a header: its title, project and branch, id, how many summaries
stand in, when, the tools used and the files changed.

Calls are one line each. A call that failed shows its output; the last few calls
show what they returned. Calls the assistant reported on afterwards are left out:
its words say what they found. A last step that was cut off has no report yet, so
there each command keeps a line with the description it was given. The transcript
ends on the last thing the log records, with nothing added after it: whoever reads
it picks up there.

## Modes

| Flag | What it does |
| --- | --- |
| `--last N` | keep the last N sessions word for word (default: as many as `--cap`'s size holds). A compaction is a boundary between sessions; N counts back across the whole transcript, and through a charge's agents before the one named |
| `--verbose` | every session word for word, every call with its full command |
| `--no-summaries` | the same cut as the default, with nothing in front of it |
| `--rungs N` | keep only the newest N summaries in front |
| `--cap N` | bring the transcript to around N lines (default 2000): as many of the last sessions word for word as fit, unless `--last` says how many, then as many older summaries; never without the newest work, the first summary or a session's newest. 0 turns it off: the newest work and every summary. `--around N` is the same option |
| `--parts N` | keep the transcript within N parts of 10,000 UTF-16 units, as pipefall's hooks insert it: when the newest work alone is longer, its oldest turns are left out, marked |
| `--no-tools` | the conversation alone: no calls or their outcomes |
| `--full-commands` | every shell command whole; by default only the last 10 exchanges keep theirs |
| `--since-gap [DAYS]` | count a silence of DAYS or more (default 7) as a boundary too |

## Examples

```
"${PIPEFALL}" transcript
"${PIPEFALL}" transcript 7c0ffee0
"${PIPEFALL}" transcript 7c0ffee0 --last 3 -o -
"${PIPEFALL}" transcript 7c0ffee0 -a --verbose
"${PIPEFALL}" transcript -p orchard --no-tools -o ~/notes/
"${PIPEFALL}" transcript 7c0ffee0 2b1d4c9a -n planting
"${PIPEFALL}" transcript 7c0ffee0 --rungs 2 --cap 1500
"${PIPEFALL}" transcript 7c0ffee0 --since-gap 14
```

## Reading one

Each transcript's preamble says whose record it is, where the whole record is and how
to render more, and what the marks in it mean. Why it renders as it does, and what it
leaves out on purpose: `docs/transcript.md`, in this skill's folder.
