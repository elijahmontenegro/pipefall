# Working on pipefall

Pipefall is Go, standard library only, built with the Go release that `go.mod`'s
`toolchain` line names.

## Building

```
git clone --single-branch https://github.com/elijahmontenegro/pipefall
cd pipefall
go run ./tools/build
```

`--single-branch` leaves out the `plugin` branch, where the releases put the
latest build: about 16 MB you don't need to build. `go run ./tools/build` writes
the binaries for macOS, Linux and Windows, on amd64 and arm64, into `dist/`, with
`SHA256SUMS`; `-targets host` builds this machine's only. `dist/pipefall` is the
launcher the plugin's hook runs: it starts the binary for the machine.

To use a build:

| How | Command |
| --- | --- |
| For one session, as a plugin | `claude --plugin-dir <folder>` |
| As a plugin, from now on | `claude plugin marketplace add <folder>`, then `claude plugin install pipefall@pipefall` |
| Directly | `dist/pipefall install` (`dist\pipefall.exe install` in PowerShell) |

## Testing

```
gofmt -l .
go vet ./...
go test ./...
```

The tests run the hooks as Claude Code does, every part at once, on made-up
projects and logs, in scratch folders only. They use pipefall's own renderer, or
a stand-in where a test needs a transcript of a known size, a slow render or a
failing one. A few use `sh`, `perl` or `git` where the machine has them, and skip
where it doesn't.

They read the order the parts went in from the parts' own notes, which pipefall
writes only while `PIPEFALL_TEST_ORDERLOG` is set. A test can't take the order
from when it sees each part end: on a busy machine it learns of the ends out of
order, and a wall clock can step back. The notes say which part each followed,
in the order they were written.

## What CI runs, and when

CI is for two things: to prove a release on all six platforms, from scratch;
and, during work, to tell whether a change broke something, above all where a
developer's machine can't run it, on macOS and on Arm. It never runs to answer
a question already answered.

- **A push to `main`, or a pull request.** `tools/ci changes` compares the
  commit with the last one on its branch whose tests passed (a pull request:
  with its base). A push of several commits is compared whole, and so is one
  whose run a newer push cancelled. A newer push cancels the run before it.
  - **Code changed:** the tests on all six platforms, from Go's build and test
    cache of the runs before (by system, machine and Go release), so only the
    packages whose code or inputs changed test again. The order's tests repeat
    three times only where what decides the order changed: `internal/carry`,
    `parts`, `standing`, `proc`, `fixture`, `go.mod` or the test workflow.
  - **Only words changed** (`*.md`, `docs/`, `skill/`, `templates/`): the docs
    tests and the plugin branch's README test, on one Linux runner.
  - **Nothing tested changed:** nothing.
- **Every Monday:** everything on all six platforms, fresh, with no cache, so a
  change in the runners themselves shows.
- **A release** calls the test workflow fresh on the tagged commit, and goes on
  only if all six platforms pass.
- **By hand** (`workflow_dispatch`): everything, fresh if asked.

Go's test cache keeps a result while the test binary, its flags, the
environment variables it read and the files it opened inside the module are
unchanged; it knows a file by its size and time. So `tools/ci stamp` gives each
file the time its content gives, since a checkout makes every file new. Go
can't see what a child process reads: `tools/build` and `tools/compare` build
pipefall with `go build`, so each opens every file of the module in
`TestTheModuleIsThisPackagesInput`, making them its inputs. A new test that
depends on something else Go can't see must do the same, or say so here.

## How the hooks are laid out

The plugin's `hooks/hooks.json` holds one entry: the upkeep, at a session's
start. The upkeep installs pipefall's program, and writes that program's entries
into the user's `settings.json`, where they do the work:

| Entries | When |
| --- | --- |
| 40 `handover` parts | An agent of a charge starts: their matcher names the charges, `^(builder\|reviewer)$` |
| 40 `restore` parts | A session or a subagent, of any kind, has been compacted |
| 1 `restore prepare` | Before a compaction, in the background |
| 1 `restore ask` | Before a compaction, and Claude Code waits for it: it adds what a PreCompact hook prints to its instructions for the summary, as it does what a person types after `/compact` |
| 1 `upkeep` | A session starts |
| 1 `tell` | A session is opened again |
| 1 `tell` | With every message: a person's, a scheduled task's, another session's, or a background agent's report |
| 1 `tell` | Before Claude calls `Agent`, `Workflow` or `SendMessage` |

A part, of either kind, has 180 seconds: `internal/parts/times.go` says why. The
upkeep keeps the list of charges current: it records each project's at a session's
start, and writes the entries again only when the list changes. `pipefall next`
does the same, so a charge made in the middle of a session is named before its
next agent starts; its first has nothing to receive. An install or an update looks
at every project Claude Code lists in its `.claude.json`.

More than one registration can fire on an event: an organisation's entries in
managed settings (`pipefall hooks --managed`) beside the person's, or a plugin
of an earlier version, whose own file held every hook. The first to claim an
event does it, and the others stand down.

`hooks/hooks.json` is generated from the binary's constants by
`go run ./tools/hooksjson`; a test fails until the committed file matches.

## One pipeline

An agent of a charge that starts, and a session or an agent of any kind that has
compacted, are one thing to pipefall: a context is being filled, and it puts in the
work that context goes on from. `internal/carry` does it, the same way for all:

```
event → conversation → lineage → transcript → parts → deliver → check
```

1. **The event names the conversation:** an agent or a session. One function reads
   what Claude Code gives a hook (`carry.go`, `read`), and only there does it
   matter which hook fired. Where the event has an `agent_id`, the conversation is
   that agent's, and its `agent_type` says the charge it carries, if it carries
   one; the event's `transcript_path` is then the log of the session that started
   it.
2. **The event is recorded, and a run of its own renders it.** A compaction gives
   notice (`restore prepare`), so its render begins before the parts start. Nothing
   gives notice of an agent's start, so the first part to come records it, under a
   lock, and starts that run. The render goes on even when the hooks have stopped
   waiting for it.
3. **The parts wait for one verdict:** ready, late or failed. The first part that
   knows writes it, with a hard link, which only one can make, and every part does
   what is written. So no part gives up while another goes in.
4. **The parts go in in order** (`internal/parts/order.go`). A part takes its place
   as soon as it knows its event. Once the verdict is in, it follows the nearest
   part before it that says its piece. A part that dies after taking its place is
   passed over at once; one that never started is waited for, for 20 seconds, and
   then shut out. Either way only its own piece is missing.

Which compaction a part belongs to is read from the conversation's own log, never
from a clock. The newest event is the parts' own as long as the log holds no reply
since, as Claude Code records none while it compacts. Once there's a verdict, the
log must also hold as many compactions since the event as it did then. Claude Code
writes a compaction's boundary after its hooks have all returned, so a part that
starts late still finds the same number, and the next compaction's parts find one
more.

Everything a project's events leave is in one folder, `state/<project>/`: the
transcripts, named for the logs they hold and for this build of pipefall, so that
`pipefall next` and the hook share one; the whole records; the events, their
verdicts and the parts' markers; and `errors.log`. Each render deletes what is over
30 days old, in every project's folder, and in the folders earlier versions used
(`keep.go`). It deletes only files with names pipefall gives, and never through a
link.

Two versions can be at work on one machine, while a new one is on trial, and the
older can take over again. So a file whose format or meaning changes gets a new
name.

A version's program and the record that names it (`install.json`) change under one
lock, `install.lock`. So whatever removes a program reads the record under that lock
first, and removes nothing where it can't read it (`prune` in `internal/register`).
Up to 0.6.0 the upkeep did neither, and could remove the version in use. That's why
such a version isn't left to watch a new one on trial (`canWatch`).

## How the parts go in

Claude Code puts the added contexts of one event's hooks into the model's input
as one block: `SubagentStart hook additional context: ` (or `SessionStart`), then
each hook's text joined by one line end, then a blank line before whatever comes
next. That prefix and that blank line are Claude Code's own. It keeps each text
exactly as printed, white space and line ends included, inserts none for an
empty one, and inserts a text whole up to 10,000 UTF-16 units. It takes the
texts in the order their hooks finish, not the order they're registered in: ten
entries made to finish in reverse went in last first. (Measured on Claude Code
2.1.340, in a scratch home with no credentials and a local stand-in for the
API: the request the model was sent, and the records the session's log keeps.)

One thing it does change. `<system-reminder>` is the tag it marks its own notes
to the model with, so in the joined texts it writes the `<` of any such tag,
opening or closing, as `&lt;`, whatever the case of its name and with white space
or not around the slash. (Measured the same way on 2.1.355.) `sent.Written` is
that rule, and a transcript goes through it before it's compared with what the
model was sent.

So the parts are the transcript and nothing else. `parts.Cut` cuts it at line
ends, each line end left for the join to put back, never leaving an empty part:
joined as Claude Code joins them, the parts are the transcript file byte for
byte. The transcript tool keeps a transcript within the parts there are entries
for (`--parts`), breaking a line too long for one.

A later transcript knows what pipefall put in by where it came from, never by a
person's words (`logs.Hooks`). First by pipefall's own record: each part notes a
fingerprint of the exact text it printed, with the agent or session and the
event (`internal/printed`, kept 90 days). Then by Claude Code's record of the
hook that printed it: a `hook_success` record before the
`hook_additional_context`, with the hook's event, its command and what it
printed. Some interactive sessions, since Claude Code 2.1.330, record only
`command hook N` for some hooks; where the command isn't recorded and pipefall's
record has no note, a text is pipefall's by how it opens: the transcript's
preamble, with the texts after it continuing it. `pipefall check` compares what
the model was sent, from Claude Code's record of the request
(`api-request-blob`), with the transcript as Claude Code writes it, byte for
byte, and falls back to joining the parts itself where a log keeps no such
record. It and the next session's upkeep also read the join Claude Code used
there; if it is ever not one line end, pipefall keeps the join seen in its
state, cuts the parts to come for it (`parts.CutWith`), and tells the person
once. A handover made before labels were dropped is also known by its parts'
labels, `[The transcript of ... before you, part K of N]`. A handover or a
restore stands there as one line. `pipefall check` reads the same records to
compare the parts with the transcript, and the next session's upkeep tells the
person, in a `systemMessage` the model never sees, of any that went in with
parts missing.

The two judge alike (`missing.Went`), and the texts come first: where they are the
transcript's pieces, one after another, it went in whole and in order. The parts'
numbers only say what is wrong with one that isn't. A session that was compacted twice
was given much of the same text twice, as other parts each time, so a text's number is
the one noted nearest to when it went in (`printed.Book.Find`).

Each version leaves what it put in to be checked by itself or a later one
(`missing.mine`). The plugin brings a program of its own, which Claude Code runs at a
session's start beside the installed one, and which is only updated with the plugin. So
it can be months older, and would judge by rules that no longer hold.

## What a handover and a restore hold

A session, or an agent with no charge, goes on from its own log alone. An agent of
a charge goes on from its charge's work too, and `charge.LineageOf` finds that:
what every other agent of the charge in the project has finished, in the order that
ended, by the last record in each one's log. What is finished is a task, not an agent:
of one still at work, its log is taken as far as its last report (`stand.finished`), and
the task it's on since is left out. An agent that has compacted comes
last in its own lineage, after them (`Lineage.With`). Nothing goes by which agent
was handed which: agents of one charge can run side by side, and following such
links loses all but one of them. Nor by a file's modification time, which backups
and scanners move.

Claude Code keeps an agent's log in the folder of the session that started it,
`<session>/subagents/`, or, where a workflow of the session's did, in its run's,
`<session>/subagents/workflows/<run>/`. Only `internal/claude/agents.go` knows
these folders.

An agent is still at work only when three things all hold:

1. its own log shows no end: no report handed back, no answer given to a workflow, no
   turn ended, no API failure and no interruption, or one after which it was messaged
   again;
2. the log of the session that started it has recorded no end for it since, nor has
   the journal of the workflow's run that did;
3. that session is running, by Claude Code's list in `~/.claude/sessions`, in the
   process the agent works in: the process is there, started when the list says, and is
   the one that started the agent or sent it its last message, so it had begun by then
   (`stand.hosted`). An agent ends with that process. The agent's own last word doesn't
   show which that is: a session can be open in two processes at once, and one of them
   can be stopped by its process ID, which nothing records. Nor does a note of the
   session's that the agent was `stopped`: a session that's opened again writes one for
   each agent whose end it doesn't find in the log, and it's wrong while the process
   before it still runs. Only a background session is different. Claude Code takes its
   agents along from one process to the next, so there any process will do, and that note
   is the only sign of one that didn't come along.

Where any of these can't be told, the agent has ended. So work cut off by a restart
is handed on, never lost. Nothing is decided by how long ago something was written.

Whoever goes on from the lineage is told, at the end of the transcript, which of the
charge's agents are at work at that moment, for which session, when each last wrote
and what it was told to do (`reader.ending`). Two reasons. The record would otherwise
leave their tasks out without a word. And a new agent whose brief only says to carry
on goes on with the step that the record ends on, which can be the very one another
agent is on; so that sentence is left out of its opening then. What the other agent
has said about its task isn't shown: tried on made-up records, new agents that were
told to carry on took it over every time.

The run that renders an event finds the lineage, once, and records it with the event:
an agent can end while the parts are starting, and parts of two transcripts would
make neither. The transcript tool then takes the work into the transcript, for
handovers and restores alike (`draft.walk` in `internal/transcript`):

1. **The newest work, whole, whatever it comes to:** everything that ended since the
   lineage last filled a context. For a session, that's since its last compaction.
   For a charge, it's since an agent that has itself ended last started, or last
   compacted, whichever came later; the agent that has just compacted counts among
   them (`Lineage.Newest`). So agents one after another leave one agent's work, and no
   finished task is ever passed over: take any, and the next agent to start
   or compact. Nothing filled a context between the two, so its work is among the
   newest then. An agent still on its first task was handed the work too, but nobody can
   go on from it yet, so it doesn't count.
2. **Work that has no report yet, whole,** back to where it began: everything since a
   turn last ended, or an agent last handed its work back (`render.Log.Open`), through
   every compaction since. An agent of a charge that was cut off leaves its step to the
   next, so for a charge it goes on into the log before, until there is a report. A log
   that doesn't record how its turns ended gives nothing to go by.
3. **Then what is before it,** one stretch more at a time, from the newest back, up to
   the size.

An agent starts with its first step (`logs.Began`), not with its log's first record.
Since 2.1.347, Claude Code opens a new agent's log with copies of what the person had
told the session that started it, each stamped with the time it was said, which can
be a day before. Read as starts, those times put agents that ran one after another
side by side.

How long a stretch is can only be known by rendering it, so the renderer reads each
log once (`render.Read`) and writes it as often as asked (`Log.Write`).

Why about 2,000 lines? The newest work goes in at any length, so the size decides only
how much older work comes with it. Most of what that work found is in the files and the
reports by then. What only its words still show is how the work is done, and one step
shows just the habits it happened to need. Two measurements stand behind the number:

- **Habits,** counted by turns of phrase in 344 agents of eight charges. An agent used
  one again about one and a half to two times as often while its record still held it.
  Of what the last twelve agents' work keeps alive that way, the last agent's alone
  keeps half, three agents' keeps three quarters, and six agents' nearly nine tenths.
  2,000 lines usually hold five to eight.
- **What later work turned out to need,** at 44 handovers and restores. With only
  the newest work, something that mattered was missing at 14 of them. Filled up to 1,000
  lines it was 10, to 1,500 lines 6, and to 2,000 lines 4.

Less would lose some of both. Much more would add little for what it costs: a line is
about 40 tokens, so 2,000 lines are about 80,000.

## What whoever is about to act is told

`pipefall tell` (`internal/tell`) follows one rule: tell whoever is about to act what they
need to know, at the moment they act, and refuse only what is never right. That gives two
cases.

**Another agent of the charge is at work.** That's normal, as a charge is shared. So
nothing is refused. Whoever starts one more is told who is on what, in the call's
`additionalContext`. Claude reads that with the call's result: at once for an agent in
the background, as most are, but for one it waits for only when that one is done. The new
agent is told at its own start either way. The hook never gives a `permissionDecision`
with it: "allow" would skip the person's own permission prompt.

**The session is running twice** (`claude.Copies`): two or more processes on Claude Code's
list each have this session, each is running and is the one listed, by its start, and each
is of the kind `interactive`. It's the last that keeps healthy sessions out. Claude Code
moves a background session from process to process under one ID, and the terminal that
shows it can be on the list too. So if any of the processes is of another kind, or one
nobody has seen yet, the hook says nothing. A false alarm would be the worst fault it could
have, as it would refuse agents to a session that's fine. For the same reason a double is
looked at again 1.5 seconds later. When one copy closes, it's off the list at once (0.01 s,
though its process went on for 5 s to run a hook).

What it says stays in the conversation, and Claude Code shows it again each time that is
opened. So the message says itself how to tell when it's over. It also says how pipefall
knows, as a model does well to distrust a command that comes from nowhere. None of it gets
into a record: it's of the moment, and a record is read later.

Saying how to tell that it's over isn't enough. Tried on three real sessions, two noticed
that the warnings had stopped, and one went on refusing, as the old ones were still in its
conversation. So once Claude has been told, or refused a call, the hook leaves a mark:
`<session>.twice`, in the project's folder of `state/`. The first message after only one
copy is left takes that away, and says that it's over. Taking it away is what decides who
says so, so of two registrations only one does. The mark is kept for 30 days like the rest
there, and not for one, as claims are: someone can come back to a session after a weekend.
A session has to be down to one process for it. Where one copy was sent to the background
there's no double to speak of any more, but it still runs in two places.

The hook runs with every message of every session, so it's held to more than the others:

- **It never exits with 2.** On these events that has Claude Code block the call, or take
  the person's message away, and it's what a Go program exits with when it panics. So a
  panic ends in `tell.Main`, and one in another goroutine is handed to whoever waits for
  it (`claude.AtOnce`). What can't be recovered from ends the program with a signal
  (`debug.SetTraceback("crash")`), except on Windows, where Go exits with 2 even then.
- **With nothing to say it leaves nothing behind:** no claim, no note, no file. A session
  that never ran twice only has it look for a mark that isn't there.
- **Its runs prove nothing.** A new version on trial is judged by how its runs end, and ten
  messages would prove one that never handed anything on. So these note only that they
  failed (`health.WatchFaults`).
- **A new version is sent a message and an agent's start before it's switched to**
  (`update.TrialRun`), and must answer both with silence. Every later version has to take
  those same two, as it does the agent's start of no charge.
- **It fits in one hook's text.** Past 10,000 characters Claude sees a file's name and the
  first 2,000, and isn't asked to read the rest. So what to do comes first, and what other
  agents were told is cut at the end, with how to read it whole.

(Measured on 2.1.358 in a scratch home, with a stand-in for the API. There, `SendMessage`
took an agent's bare ID and not `agent-<id>`, so the hook gives the bare one.)

## What pipefall asks of the summary

The record holds the words, and the summary what Claude Code's model makes of them.
Pipefall leaves the summary alone but for one request (`carry.Request`), as one thing was
lost there that no size of record brings back. The summary lists the person's messages,
and a short yes among them says nothing without the words it answered. In a long session,
of fourteen things settled in three old stretches of it, seven were left after two
compactions; with the request, twelve. Asking for a list of all that is settled instead
kept thirteen, but it adds a section, has the model judge what is settled, and grows. A
note beside the message keeps the person's own words next to what they were about.

## What a transcript opens with

`internal/transcript/opening.go` writes what stands in front of the sessions. What it
says of the record follows from two things: whether the transcript holds other agents'
work of the reader's charge, and whether it ends with the reader's own log (`reader`).
The second also says whether the reader holds a summary Claude Code wrote of that
work. If not, and the last log stops right after a compaction, the transcript ends
with that summary (`render.Options.Held`).

The notes on how to read it go by what is there: `render.MarksOf` finds which of the
renderer's marks the body holds, and each has its note. So a new kind of mark needs a
field in `render.Marks` and a note in `opening.go`.

## Checking a change to the renderer

`tools/compare` compares two builds on your own sessions:

```
go run ./tools/compare render -a HEAD -pick 6 -agents 4
go run ./tools/compare render -a HEAD -all -j 4 -- --verbose
go run ./tools/compare restore -a HEAD -pick 3
go run ./tools/compare handover -a HEAD -j 4
```

- `-a` names the build to compare against: a pipefall binary, or any revision of
  the repository, which it builds. `-b` names the other, the working tree unless
  given.
- `render` runs `pipefall transcript` on each log with both builds, the flags
  after `--` included. It compares the transcripts, the whole records beside them,
  their names and the notes.
- `restore` does the same for what pipefall puts back after a compaction. It gives
  each build the hooks' own events, as Claude Code does, then starts the parts, and
  checks that they insert the transcript whole and in order.
- `handover` replays every past start of your charges, in the projects you name by
  their folders or in all of them: it lays the charge's logs out in a scratch folder
  as they stood when each agent started, and has both builds hand them on. It says
  how many agents, lines and parts the starts were handed; which finished agents each
  build leaves out of every later start; which starts had more work to hand on than
  fits the 40 parts, and whose work went entirely; which starts were handed the
  unfinished task of an agent that was still running, or not what it had finished; and
  at how many starts both builds handed on the same document. It names agents by the
  first eight characters of their ids,
  and `-each` prints a line for every start.
- Each difference is reported by kind (a block missing, extra, moved or reworded,
  spacing, an elision, the transcript's structure) and by position, never by what a
  log says, so a run can be shared.
- With no log named, `-pick`, `-agents` and `-exports` choose logs of every size,
  and `-all` takes every one.

## Releasing

A release is a tag, `v` and the version in `.claude-plugin/plugin.json`, on a
clean commit. The release workflow runs the tests on all six platforms, fresh,
and goes on only if they pass. It builds the six binaries on Linux, macOS and
Windows, and goes on only if all three built the same bytes. Then it:

1. adds the release to the index, `RELEASES`, and signs it with the release key;
2. replaces the `plugin` branch with one commit: the plugin with its binaries, the
   launcher and the macOS and Linux binaries recorded as programs. It keeps no
   older build: the plugin's binaries only start pipefall's installed program, which
   updates itself from the releases;
3. publishes the GitHub release, with the binaries, `SHA256SUMS`, `RELEASES` and
   its signature, the installers and `LICENSE`, as the updater and the one-line
   installs expect.

The only setup on GitHub is an environment named `release`, its deployments
limited to `v*` tags, holding one secret, `PIPEFALL_RELEASE_KEY`: the private
release key. Only the job that publishes runs in that environment, so no other
job, branch or workflow can read the key. The workflow pushes the branch with its
own token. Without the secret, the release stops before it changes anything, and
says so.

`go run ./tools/releases make` and `push` are the workflow's steps; their tests
make two releases into a scratch repository.

## Where things are

| Where | What |
| --- | --- |
| `cmd/pipefall/` | The command, and the tests that run it whole |
| `internal/` | Its packages: the renderer (`render`, `transcript`, `logs`, `clean`, `paste`), what the hooks put in (`carry`, the pipeline; `charge`, which work it is; `parts`, the cut and the order; `check` and `missing`, whether it went in) and what they say (`tell`), installing and updating (`register`, `hooks`, `settings`, `update`, `own`) |
| `.claude-plugin/`, `hooks/hooks.json`, `dist/pipefall` | The plugin: its manifest, its one hook, and the launcher it runs |
| `skill/`, `templates/`, `docs/` | The skills pipefall installs, and what they carry |
| `install.sh`, `install.ps1` | The one-line installers |
| `.github/workflows/` | The tests, run for what changed, and the release on every tag |
| `tools/` | `build`, `hooksjson`, `releases` (the signed release index, and a release made from a build), `compare`, and `ci` (what a CI run has to test, and the files' times) |

The skills pipefall installs are `skill/SKILL.md` (with `templates/charge.md` and
`docs/case-study.md`) and `skill/transcript/SKILL.md` (with `docs/transcript.md`),
carried in the binary. They aren't under `skills/`, where Claude Code would load
them as the plugin's own: pipefall installs them itself, so they work where the
plugin can't load, and the transcript skill only where its name is free.

`docs/case-study.md` tells how two charges built a web application: what carried
forward from one agent to the next, and the incident behind each rule of the
practice.
