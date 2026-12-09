# Rendering a session as a transcript

`pipefall transcript` renders a Claude Code session's log as a readable
transcript: prompts, replies, tool calls and what failed, in order. It is the
renderer the handover and the restore use, so what you render reads as what an
agent is given. This page says how to run it, what a transcript holds, and why.
The transcript skill (`SKILL.md`, beside this folder) says the same for Claude.

## Running it

```
pipefall transcript
pipefall transcript 7c0ffee0
pipefall transcript 7c0ffee0 --last 3 -o -
pipefall transcript -l
pipefall transcript 7c0ffee0 -a --verbose -o ~/notes/
pipefall transcript -p orchard --no-tools --rungs 2
pipefall transcript 7c0ffee0 2b1d4c9a -n planting --cap 1500
```

With no session named, it renders the newest session of the project you're in.
It writes two files, named for the session's title, into `~/Documents`:

- **the transcript:** a preamble on how to read it, a header for each session,
  the session's compaction summaries standing in for everything before its last
  stretch, then that stretch word for word;
- **the whole record:** every stretch word for word, with no summary standing in,
  for anything the transcript leaves out.

A session is named by its id, the start of one, or the path to its `.jsonl` file.
A subagent is named the same way, by its `agent-...` id, whichever session started
it. Several render as one transcript, oldest first. A claude.ai conversation exported
as `.jsonl`, in `~/Downloads` or the folder `CLAUDE_EXPORTS` names, renders by its
name.

## Options

| Option | What it does | Default |
| --- | --- | --- |
| `-p`, `--project PATH\|NAME` | The project's folder, or a fragment of its name | the folder you're in |
| `-a`, `--all-projects` | Looks in every project | |
| `-l`, `--list` | Lists the sessions instead | |
| `--limit N` | How many `--list` shows | 20 |
| `--tags` | Counts the tags in the logs, and says how each is treated | |
| `-o`, `--output DIR\|FILE` | A folder to write into, or the transcript's exact path; `-` prints the transcript | `~/Documents` |
| `-n`, `--name NAME` | Names the transcript in place of the session's title | |
| `--last N` | Keeps the last N sessions word for word | 1 |
| `--verbose` | Every session word for word, every command whole | |
| `--no-summaries` | The default's cut, with no summaries in front of it | |
| `--rungs N` | Keeps only the newest N summaries | all |
| `--cap N` | Brings the transcript to around N lines by leaving out older summaries; 0 turns it off. `--around N` is the same option | 2000 |
| `--parts N` | Keeps the transcript within N parts of 10,000 UTF-16 units, as pipefall's hooks insert it | no limit |
| `--no-tools` | The conversation alone, without calls or their outcomes | |
| `--full-commands` | Every shell command whole | the last 10 exchanges' |
| `--since-gap [DAYS]` | Counts a silence of DAYS or more as a boundary too | off; 7 days when given bare |
| `-h`, `--help` | Says all this, and stops | |

## What it looks like

The start of a transcript and the end of its last session, made up and cut short:

```text
# Context for continuing this work

This is the verbatim record of the session you are picking up. …

**The whole record is at `~/Documents/orchard_7c0ffee0_transcript_all.md`** …

# Session: Planting the orchard (7c0ffee0)
- project: `~/work/orchard` (main)
- when: 2026-11-02 09:14 → 11:40 UTC
- tools used: Bash 12, Edit 5

### 1 of 2
The person asked for a plan of the orchard: five rows, pears on the north side …

❯ The pear row needs a gap for the mower.
● Row 3 is a metre further east now; the plan and the map agree.
⎿ Bash(go test ./...)
  ⎿ ok  	example.com/orchard	0.21s
```

## Who reads it

A transcript is usually read by someone carrying on the work. That's the next
agent of a charge, which pipefall starts with its predecessors' last sessions in
its context. Or a session whose context just compacted, which pipefall gives its
own transcript back: its restore. Or a person who wants to know what happened. Each needs the same
things:

- **the words of the people and the agents themselves,** not an account of them.
  What was tried, found, decided and refused carries forward only as it was said;
- **what failed,** since a failure is a fact the next reader needs, and a
  success's output rarely is;
- **where the record stops.** The transcript ends on the last thing that
  happened, with nothing added, so the reader carries on from there;
- **a way to everything else.** What the transcript leaves out is in the whole
  record beside it, and the transcript says where.

So the renderer keeps words whole, and cuts what costs reading and tells nothing.
Each time, it says what it cut and where to find it.

## Sessions

A log is one Claude Code session as a file. A long session compacts many times:
Claude Code replaces its history with a summary, and carries on in the same file.
Each compaction is a boundary. The stretches between them are the sessions the
renderer counts.

- **`--last N`** keeps the last N sessions word for word. It counts back from the
  end of the whole transcript. When a log runs out, it carries on into the log
  before it.
- **An agent's log goes back to the agent before it.** A charge's agent starts
  with its predecessor's transcript in its context: that's the link. When the
  sessions named hold fewer than N, the log the first was handed goes in front.
- **`--since-gap [DAYS]`** makes a long silence a boundary too. It's off unless
  asked: a silence can end a piece of work or pause one, and the log doesn't say
  which.
- **Several logs render as one transcript,** oldest first, each under its own
  header. A log record already printed is never printed again. So sessions that share
  a history, such as a session resumed in a new file or forked, show it once.

## The cut and the summaries

By default the last session goes in word for word, with the compaction summaries
in front of it, oldest first, each under `### N of M`. The session wrote them
itself as it went. So they are the best short account of what is older, and the
reader can ask for more.

- **A summary repeats the one before it.** Each was written from the one before,
  plus the work since. A line a later summary repeats word for word is printed
  only there. So an older summary can be short: it holds what the later ones
  stopped carrying.
- **`--rungs N`** keeps only the newest N. The newest few carry every standing
  constraint, since those are restated in nearly every summary. What an old one
  holds alone is passing working state.
- **`--cap N`** (or `--around N`) brings the transcript to around N lines, 2000 by
  default, by leaving out older summaries. It never leaves out the word-for-word
  stretch, the first summary or the newest. It counts the sessions' lines, not the
  fixed preamble in front of them, and says how many summaries went.
- **`--parts N`** keeps the transcript within N parts of at most 10,000 UTF-16
  units, cut between lines: what pipefall's hooks insert, one part a hook entry.
  The cap can't shorten a word-for-word stretch, such as a long session that
  never compacted, so this leaves out its oldest turns, as few as it can, and
  marks the place: **Left out for length.**, how many lines, and that they're in
  the whole record. A line too long for a part is broken in two.
- **`--no-summaries`** makes the same cut with nothing in front. It's the smallest
  transcript, and the only one where a span of the work has no account at all.
- **`--verbose`** renders every session word for word.

**The whole record is always written beside the transcript:** every stretch word
for word, no summary standing in, marked the same way. The transcript's preamble
names it. So a reader holding only the transcript can find anything it left out,
by search, with line numbers to cite.

## What a session becomes

- **A prompt** is `❯` and the words. **A reply** is `●` and the words, cleaned of
  terminal colour codes and of the reminders Claude Code adds around them.
- **A call** is one line: `⎿`, and the tool with its arguments. An argument longer
  than 800 characters, such as a file's new contents, becomes `…`: what was
  written is on disk. A timeout and a call's description are left off; the
  description comes after the call.
- **A failure** shows the first 12 lines of what the call returned: enough to
  reach the error under the exit code's line.
- **A success** shows nothing, except for the last 5 calls before the assistant
  stopped. Those show up to 40 lines of what they returned, the end where it's
  long. They are work in flight: nothing after them says what they found.
- **A call the assistant reported on afterwards is left out** in the default
  mode. Its words say what the call found, more briefly than the call did. The
  header still counts every call.
- **A lookup** (reading, searching or listing a file) is left out with its result.
  It's how an answer was found, never what is now known, and the file can be read
  again.
- **An old shell command** shows as `Bash(…)` with its description. Only the last
  10 exchanges keep their commands whole: a command from long ago, run again,
  answers about a repository that has moved on. `--full-commands` keeps them all.
- **A message to another agent,** and an agent's report back, are speech, under
  the call that sent it. A background task's completion and an image a call opened
  are outcomes of their calls, never shown as a prompt.
- **A loop's tick** that repeats is shown once.
- **Thinking** is printed only where a message said nothing else, since newer
  sessions keep their running commentary there. Thinking beside a message's own
  words is not printed: the words are what was said.
- **Breaks are marked:** a compaction; the context limit, when it forced one; a
  silence of six hours or more; a turn the person interrupted; and a message typed
  while the agent was busy, where it was sent.
- **A branch the session left,** such as a rewind or an answer generated again, is
  no part of what happened next, and is left out.
- **A claude.ai conversation** exported as `.jsonl` renders the same way. A reply
  claude.ai cut off mid-way ends in an interruption, as an interrupted turn of
  Claude Code's does.

## What others put in

- **A charge's handover** is the transcript of the agents before, which a hook put
  in an agent's context as it started. It's never rendered again. One line names
  the sessions it held, says which are in this transcript, and says how to render
  the rest. Where a log it names is gone, the handover is kept whole, as the one
  account of that session left.
- **A restore** is a session's own transcript, which pipefall put back after the
  session compacted. One line stands in its place, saying how many parts and lines
  went in, or that it was late or couldn't be made. It's never rendered, so
  restores never nest. It's no link to another session, and the paste rules below
  never see it.
- **A pasted transcript.** Before pipefall, people carried context by pasting a
  transcript into a prompt. Rendered again, such a paste doubles the transcript
  it's in. So a paste of 20,000 characters or more, or one that opens like a
  transcript, that restates what the rest already holds is cut to a note. Its
  words are compared in runs of 12, and where a run of 10,000 characters or more
  was said before, that run goes. A paste shaped like a transcript, 200 lines or
  more with 40 turn marks or more, is cut to a note saying to render that
  conversation directly. Everything a person typed around a paste stays.

## The header and the name

Each session's header says its title, its project and branch, its id, how many
summaries stand in for what came before, when it ran, the tools it used and how
often, the skills it loaded, and the files it changed, by folder.

A transcript is named for the session's title (or `-n NAME`), the start of its id,
how many sessions more it holds, and any mode that changes what is in it:
`orchard_7c0ffee0+2_transcript_last-3.md`. The same session in the same mode
always gets the same name, so rendering it again replaces the copy before.

## Always the same

The same log renders the same transcript every time. Where an order could vary,
such as which of two overlapping messages comes first, the one seen first wins.
A timestamp without an offset is read as UTC, so a log mixing the two forms still
renders. A log record the renderer can't read is marked where it stands, and the rest
renders.

## Inside pipefall

The renderer is part of pipefall's binary, in Go's standard library only, and
runs in the hook's own process: nothing else is installed or run. A handover's
render is made once, however many of the hook's parts ask for it. A restore reads
the session's log only as far as it stood when the compaction began, though
Claude Code goes on writing it.
