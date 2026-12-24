# How a session becomes a transcript

`pipefall transcript` turns a Claude Code session's log into readable text: the
prompts, the replies, the tool calls and what failed, in order. Handovers and
restores are made the same way, so a transcript you write out reads exactly like
what an agent is given. This page says how to run it, what goes into a
transcript, and why. The transcript skill (`SKILL.md`, next to this folder) tells
Claude the same.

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

With no session named, it writes out the newest session of the project you're
in. It writes two files into `~/Documents`, named after the session's title:

- **the transcript:** a short note on what it is and how to read it, a header for
  each session, the summaries Claude Code wrote at each compaction (covering the
  older work), then the newest work word for word, about 2,000 lines in all;
- **the whole record:** every part of every session word for word, with no
  summaries in place of anything, for whatever the transcript left out.

You can name a session by its id, the start of its id, or the path to its
`.jsonl` file. A subagent is named the same way, by its `agent-...` id, whichever
session started it. Name an agent of a charge and you get what the agent after it
was given: its own work, and before that the work of the charge's agents that
ended before it. Name several sessions and they're written out as one transcript,
oldest first, just those. A claude.ai conversation exported as `.jsonl`, in
`~/Downloads` or the folder `CLAUDE_EXPORTS` names, can be named too.

## Options

| Option | What it does | Default |
| --- | --- | --- |
| `-p`, `--project PATH\|NAME` | The project's folder, or part of its name | the folder you're in |
| `-a`, `--all-projects` | Looks in every project | |
| `-l`, `--list` | Lists the sessions instead | |
| `--limit N` | How many sessions `--list` shows | 20 |
| `--tags` | Counts the tags in the logs, and says how each is treated | |
| `-o`, `--output DIR\|FILE` | A folder to write into, or the transcript's exact path. `-` prints it, and puts the whole record in pipefall's own folder, `~/.claude/pipefall/state/`, for 30 days | `~/Documents` |
| `-n`, `--name NAME` | Names the transcript, in place of the session's title | |
| `--last N` | Keeps the last N sessions word for word | the newest work, and the sessions before it as far as `--cap` allows |
| `--verbose` | Every session word for word, and every command in full | |
| `--no-summaries` | Leaves out the summaries of older work | |
| `--rungs N` | Keeps only the newest N summaries | all |
| `--cap N` | Brings the transcript to around N lines: as many of the last sessions word for word as fit, unless `--last` says how many, and as many of the older summaries. 0 turns this off, and keeps the newest work and every summary. `--around N` does the same | 2000 |
| `--parts N` | Keeps the transcript within N parts of 10,000 UTF-16 units each, the way pipefall's hooks send it | no limit |
| `--no-tools` | The conversation alone, without tool calls or what they returned | |
| `--full-commands` | Every shell command in full | only the last 10 exchanges' |
| `--since-gap [DAYS]` | Treats a silence of DAYS or more as the start of a new session too | off; 7 days if no number is given |
| `-h`, `--help` | Shows all this | |

## What it looks like

The start of a transcript and the end of its last session, made up and cut short:

```text
# Context for continuing this work

This is the verbatim record of the sessions you are picking up. …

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

A transcript is usually read by someone carrying on the work. That might be the
next agent of a charge, which pipefall starts with the latest work of the agents
before it. It might be a session or a subagent that was just compacted, which
pipefall gives its own transcript back. Or it might be a person who wants to know
what happened. They all need the same things:

- **what people and agents actually said,** not someone's account of it. What
  was tried, found, decided and turned down only comes forward as it was said;
- **what failed,** because a failure is something the next reader needs to know,
  and what a successful command printed rarely is;
- **where the record stops.** The transcript ends with the last thing that
  happened, and nothing after it, so the reader carries on from there;
- **a way to find everything else.** What the transcript leaves out is in the
  whole record next to it, and the transcript says where that is.

So the words are kept whole, and what takes reading but adds nothing is cut.
Each time something is cut, the transcript says so and where to find it.

## The note at the start

Every transcript opens with a note to its reader. It says three things.

**What the record is.** That depends on whose work it holds, and on what the reader
has besides:

| The transcript holds | It's for | The note begins |
| --- | --- | --- |
| A session's or a subagent's own work | The session or subagent itself, after a compaction, or whoever has it written out | "This is the verbatim record of the sessions you are picking up. …" |
| The work of a charge's agents | A new agent of the charge, or whoever has one of its agents written out | "This is the record of your charge: one role, carried by the agents before you and now by you. …" It says that the reader's brief comes after the record, and is the newer of the two |
| The work of a charge's agents, then the reader's own | An agent of the charge, after a compaction | The same, but it says that the record ends with the reader's own work, and goes on from there |

A reader that was compacted has Claude Code's summary of the same work in front of
it too, so the note says to trust the record where they differ. A new agent has no
such summary, and isn't told of one.

**Where the whole record is,** and how to write out more of it.

**What the marks mean,** but only the ones that are in this transcript. One in which
nothing was compacted says nothing about compactions.

## Sessions

A log is one Claude Code session, or one subagent, saved as a file. A long one
compacts many times: each time, Claude Code replaces the conversation so far with a
summary and carries on in the same file. Each compaction is a boundary, and the
pieces between boundaries, where any work was done in them, are what the transcript
counts as sessions.

- **By default, the size decides how many go in.** The newest work goes in first,
  all of it, however long it is: that's the last session. Then the ones before it,
  newest first, each one whole, for as long as the transcript stays within about
  2,000 lines, or ends up nearer to that than without it. When one log runs out,
  it carries on into the log before it. `--cap N` sets another size.
- **Work with no report yet goes in whole,** back to where it began, even where that is
  several sessions back: a turn that was compacted in, or, for an agent of a charge, a
  step that several agents in a row were cut off in.
- **`--last N`** keeps the last N sessions word for word instead, counting back
  from the end the same way.
- **An agent of a charge comes with the agents before it.** The log before an
  agent's is that of the charge's agent that ended just before it, and so on back,
  whichever session or workflow started them. The newest work is then everything the
  charge's agents finished since one of them last started or was compacted. That's
  this agent's own work when they ran one after another, and the work of all of them
  when several ran side by side. Of one that was still at work when this one ended,
  the tasks it had finished by then are there. So the transcript of an agent is what
  the next agent of its charge was given. That one was also told who was at work at the
  time, and on what, which is left out here, as it's over.
- **`--since-gap [DAYS]`** treats a long silence as a boundary too. It's off
  unless you ask for it: a silence might end a piece of work or just pause it,
  and the log doesn't say which.
- **Several logs become one transcript,** each under its own header: the ones you
  name, in the order they started, or a charge's agents, in the order they ended.
  Nothing in the logs is printed twice, so sessions that share a history, such as
  a session resumed in a new file, or a fork, show it once.

## The summaries

In front of what goes in word for word come the compaction summaries for the older
work in the same log, oldest first, each headed `### N of M`. The session wrote
these itself as it went, so they're the best short account of that work, and the
reader can always ask for more. A log the transcript doesn't reach back to gives
nothing, unless you named it: then it gives its summaries.

- **Each summary repeats much of the one before.** Each was written from the
  previous summary plus the work since. Where a later summary repeats a line word
  for word, the line is printed only in the later one. So an older summary can
  look short: it holds only what the later ones stopped mentioning.
- **Where a log stops right after a compaction,** the summary of that one comes at
  the end, because it's the last account of what was going on. A session or a
  subagent that gets its own record back doesn't need it there: Claude Code has just
  given it that summary.
- **`--rungs N`** keeps only the newest N. The newest few carry every standing
  instruction, since those get restated in nearly every summary. What only an old
  summary mentions is usually short-lived working detail.
- **`--cap N`** (or `--around N`) is the size, 2000 lines by default. Recent work
  comes first: a session goes in word for word before any summary of older work
  does. Of the summaries, the older ones are dropped until the transcript is at
  around N lines, but never the first, or the newest of any session. It counts the
  sessions' lines, not the fixed note at the start, and says how many summaries
  were dropped.
- **`--parts N`** keeps the transcript within N parts of at most 10,000 UTF-16
  units each, cut between lines, the way pipefall's hooks send it, one part per
  hook. An earlier session that wouldn't fit whole is left out, and older
  summaries go before any recent work does. The newest work can still be too long
  by itself: a long session that never compacted, or the work of many agents that
  ran side by side. Then this drops its oldest turns, as few as it can, and marks
  the place with **Left out for length.**, how many lines went and whose they were,
  and that they're in the whole record. A line too long for one part is split in
  two.
- **`--no-summaries`** makes the same cut with no summaries in front. It's the
  smallest transcript, and the only one with a stretch of work that isn't covered
  at all.
- **`--verbose`** writes out every session word for word.

**The whole record is always saved next to the transcript,** with every session
word for word and no summaries in place of anything, marked the same way. When the
transcript is printed (`-o -`), it's saved in pipefall's own folder instead. The
note at the start of the transcript names it, so a reader who has only the
transcript can search the whole record for anything it left out, with line
numbers to point to.

## What a session turns into

- **A prompt** is `❯` and the words. **A reply** is `●` and the words, without
  terminal colour codes and without the reminders Claude Code adds around them.
- **A tool call** is one line: `⎿`, the tool, and what it was given. Anything it
  was given that's longer than 800 characters, such as a file's new contents,
  becomes `…`: the file itself has it. A call's timeout is left off, and its
  description, the short note Claude writes saying what the call is for, follows
  the call.
- **A failure** shows the first 12 lines of what the call returned: enough to
  reach the error under the line with the exit code.
- **A success** shows nothing, except for the last 5 calls before Claude stopped.
  Those show up to 40 lines of what they returned, the end of it when it's long,
  since nothing after them says what they found.
- **A call Claude talked about afterwards is left out** by default. What Claude
  said about it covers what it found, more briefly than the call's output. The
  session's header still counts every call.
- **A step that was cut off** has no report to stand in for its calls: the context
  filled, say, or someone stopped it. So in the transcript's last session, each
  command since the last report keeps one line, `Bash(…)` and the description
  Claude gave it, in its place among the words. A call without a description is left
  out as usual.
- **Reading, searching or listing files** is left out, along with what it
  returned. It's how an answer was found, not what's now known, and the files can
  be read again.
- **An older shell command** shows as `Bash(…)` with its description. Only the
  last 10 exchanges keep their commands in full: an old command run again would
  answer about a repository that has since moved on. `--full-commands` keeps them
  all.
- **A message to another agent,** an agent's report back, and its answer to a
  workflow that started it are printed as what was said. A background task
  finishing, and an image a call opened, are shown as results of their calls, never
  as a prompt.
- **What you had told the session before it started a subagent** isn't said to the
  subagent. Claude Code copies it into the subagent's log as background, and it's
  left out, like any reminder.
- **A repeating check from a loop** is shown once.
- **Claude's thinking** is printed only at points where Claude wrote nothing
  else. In newer sessions Claude often works through tool calls without writing
  anything, and there its thinking is the only account of what it was doing.
  Where Claude did write something, its thinking is left out: what it wrote is
  what it said.
- **Breaks are marked:** a compaction; the context limit, when it forced one; a
  silence of six hours or more; a turn the person interrupted; and a message
  typed while the agent was busy, at the point it was sent.
- **A path the session abandoned,** such as a rewound turn or a regenerated
  answer, isn't part of what happened next, and is left out.
- **A claude.ai conversation** exported as `.jsonl` is written out the same way.
  A reply claude.ai cut off part way ends with an interruption, as an
  interrupted turn in Claude Code does.

## What others put in

- **A handover** is the transcript of the agents before, which a hook put into an
  agent's context when it started. It's never written out again. One line in its
  place names the sessions it held, says which of them are in this transcript,
  and says how to write out the rest. If a log it names is gone, the handover is
  kept whole, since it's the only account of that session left.
- **A restore** is what pipefall put back after a compaction: a session's or a
  subagent's own transcript, after the work of its charge's other agents where it's
  one of a charge. One line in its place says how many parts and lines went in,
  or that it was late or couldn't be made. It's never written out again, so
  restores never end up inside each other. It isn't a link to another session,
  and the rules for pastes below never apply to it.
- **A pasted transcript.** Before pipefall, people carried context over by
  pasting a transcript into a prompt. Written out again, such a paste doubles the
  transcript it's in. So a paste of 20,000 characters or more, or one that opens
  like a transcript, is cut to a note where it repeats what the rest already
  holds. Its words are compared 12 at a time, and wherever 10,000 characters or
  more in a row were said before, those go. A paste shaped like a transcript, 200
  lines or more with 40 or more turn marks, is cut to a note saying to write out
  that conversation directly. Everything the person typed around a paste stays.

## The header and the name

Each session's header gives its title, its project and branch, its id, how many
summaries stand in for older work, when it ran, which tools it used and how often,
the skills it loaded, and the files it changed, grouped by folder.

A transcript is named after the session's title (or `-n NAME`), the start of its
id, how many more sessions it holds, and any option that changes what's in it:
`orchard_7c0ffee0+2_transcript_last-3.md`. The same session with the same options
always gets the same name, so writing it out again replaces the earlier copy.

## Always the same

The same log always gives the same transcript. Where an order could vary, such as
which of two overlapping messages comes first, the one seen first wins. A
timestamp without a time zone is read as UTC, so a log mixing the two still
works. A record in the log that can't be read is marked where it stands, and the
rest is written out as usual.

## Inside pipefall

The code that makes transcripts is part of pipefall's program and uses only Go's
standard library: nothing else is installed or run. A handover or a restore is
written out once, by a separate run of pipefall, while the hook's parts wait for it.
If it takes too long, the parts stop waiting, and that run still finishes. A restore
reads the log only as far as it went when the compaction began, even though Claude
Code keeps writing to it.
