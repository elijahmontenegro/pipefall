# How a transcript is rendered, and why

Read this to know why a transcript holds what it holds, and what it leaves out on
purpose. The `transcript` skill (`SKILL.md`, beside this folder) says how to run
it.

## Who reads it

A transcript is usually read by someone carrying on the work: the next agent of a
charge, which pipefall starts with its predecessors' last sessions in its context;
a session whose context just compacted, which pipefall gives its own record back;
or a person who wants to know what happened. Each needs the same things:

- **the words of the people and the agents themselves,** not an account of them.
  What was tried, found, decided and refused carries forward only as it was said;
- **what failed,** as a failure is a fact the next reader needs and a success's
  output rarely is;
- **where the record stops,** so the reader resumes there and nowhere else;
- **a way to everything else.** What the document leaves out is in the whole
  record beside it, and the document says where.

So the renderer keeps words whole, cuts what costs reading and tells nothing, and
says each time what it cut and where to find it.

## Sessions

A log is one Claude Code session as a file. A long session compacts many times:
Claude Code replaces its history with a summary and carries on in the same file.
Each compaction is a boundary, and the stretches between them are the sessions the
renderer counts.

- **`--last N`** keeps the last N sessions word for word. It counts back across
  the whole document, from its end, and when a log runs out it carries on into the
  log before it.
- **An agent's log goes back to the agent before it.** A charge's agent starts
  with its predecessor's transcript in its context. That is the link: when the
  sessions named hold fewer than N, the log the first was handed goes in front.
- **`--since-gap [DAYS]`** makes a long silence a boundary too. It is off unless
  asked: a silence can end one piece of work or pause one, and the log doesn't say
  which.
- **Several logs render as one document,** oldest first, each under its own
  header. A record already printed is never printed again, so sessions that share
  a history (a session resumed in a new file, or forked) show it once.

## The cut and the summaries

The default keeps the last session word for word and puts the compaction
summaries in front of it, oldest first, each under `### N of M`. They were written
by the session itself as it went, so they are the best short account of what is
older, and the reader can ask for more.

- **A summary repeats the one before it.** Each was written from the one before
  plus the work since. A line a later summary repeats word for word is printed only
  there, so an older summary can be short: it holds what the later ones stopped
  carrying.
- **`--rungs N`** keeps only the newest N. The newest few carry every standing
  constraint, since those are restated in nearly every summary; what an old one
  holds alone is transient working state.
- **`--cap N`** (`--around N` is the same option) brings the document to around N
  lines, 3000 by default, by leaving out older summaries: never the verbatim
  stretch, the first summary or the newest. It counts the sessions' lines, not
  the fixed preamble in front of them, and says how many went.
- **`--no-summaries`** makes the same cut with nothing in front: the smallest
  document, and the only one where a span of the work has no account at all.
- **`--verbose`** renders every session word for word.

**The whole record is always written beside the document:** every stretch word
for word, no summary standing in, marked the same way. The document's preamble
names it, so a reader holding only the document can find anything it left out,
by search, with line numbers to cite.

## What a session becomes

- **A prompt** is `❯` and the words; **a reply** is `●` and the words, cleaned of
  terminal colour codes and of the reminders Claude Code adds around them.
- **A call** is one line, `⎿` and the tool with its arguments. An argument longer
  than 800 characters, such as a file's new contents, becomes `…`: what was
  written is on disk. A timeout and a call's description are left off; the
  description comes after the call.
- **A failure** shows the first 12 lines of what the call returned: enough to
  reach the error under the exit code's line.
- **A success** shows nothing, except for the last 5 calls before the assistant
  stopped, which show up to 40 lines of what they returned, the end where it is
  long. Those are work in flight: nothing after them says what they found.
- **A call the assistant reported on afterwards is left out** in the default
  mode: its words say what the call found, more briefly than the call did. The
  header still counts every call.
- **A lookup** (reading, searching, listing a file) is left out with its result.
  It is how an answer was found, never what is now known, and the file can be
  read again.
- **An old shell command** shows as `Bash(…)` with its description. Only the last
  10 exchanges keep their commands whole: a command from long ago, run again,
  answers about a repository that has moved on. `--full-commands` keeps them all.
- **A message to another agent,** and an agent's report back, are speech, under
  the call that sent it. A background task's completion and an image a call opened
  are outcomes of their calls: never shown as a prompt.
- **A loop's tick** that repeats is shown once.
- **Thinking** is printed only where a message said nothing else, since newer
  sessions keep their running commentary there. Thinking beside a message's own
  words is not printed: the words are what was said.
- **Breaks are marked:** a compaction, the context limit when it forced one, a
  silence of six hours or more, a turn the person interrupted, and a message typed
  while the agent was busy, where it was sent.
- **A branch the session left** (a rewind, an answer generated again) is no part
  of what happened next, and is left out.
- **A claude.ai conversation** exported as `.jsonl` renders the same way. A reply
  claude.ai cut off mid-way ends in an interruption, as an interrupted turn of
  Claude Code's does.

## What others put in

- **A charge's handover** is the transcript of the agents before, which a hook put
  in an agent's context as it started. It is never rendered again: one line names
  the sessions it held, and says which are in this document and how to render the
  rest. Where a log it names is gone, the handover is kept whole, as the one
  account of that session left.
- **A restore** is a session's own record, which pipefall put back after the
  session compacted. One line stands in its place, saying how many parts and lines
  went in, or that it was late or could not be made. It is never rendered, so
  restores never nest; it is no link to another session; and the paste rules
  below never see it.
- **A pasted transcript.** Before pipefall, people carried context by pasting a
  transcript into a prompt; pasted again into a rendering, it doubles the
  document. A paste of 20,000 characters or more (or one that opens like a
  transcript) that restates what the document already holds is cut to a note:
  its words are compared in runs of 12, and where a run of 10,000 characters or
  more was said before, that run goes. A paste shaped like a transcript, 200
  lines or more with 40 turn marks or more, is cut to a note saying to render that
  conversation directly. Everything a person typed around a paste stays.

## The header and the name

Each session's header says its title, its project and branch, its id, how many
summaries stand in for what came before, when it ran, the tools it used and how
often, the skills it loaded, and the files it changed, by folder.

A document is named for the session's title (or `-n NAME`), the start of its id,
how many sessions more it holds, and any mode that changes what is in it:
`orchard_7c0ffee0+2_transcript_last-3.md`. The same session in the same mode
always gets the same name, so rendering it again replaces the copy before.

## Always the same

The same log renders the same document every time. Where an order could vary,
such as which of two overlapping messages comes first, the one seen first wins.
A timestamp without an offset is read as UTC, so a log mixing the two forms still
renders. A record the renderer can't read is marked where it stands, and the rest
renders.

## Inside pipefall

The renderer is part of pipefall's binary, in Go's standard library only, and
runs in the hook's own process: nothing else is installed or run. A handover's
render is made once however many of the hook's parts ask for it. A restore reads
the session's log only as far as it stood when the compaction began, though
Claude Code goes on writing it.
