# pipefall

[![tests](https://github.com/elijahmontenegro/pipefall/actions/workflows/test.yml/badge.svg)](https://github.com/elijahmontenegro/pipefall/actions/workflows/test.yml)

Keeps Claude Code work going when a context runs out.

When a session's context window fills, Claude Code compacts it: it replaces the
conversation with a summary Claude writes, and the session goes on from that. It
does the same for a subagent, unless you've turned auto-compact off. Then the
subagent stops, and the session starts a new one. A new subagent knows only what
the session tells it: some instructions, and a summary written from what the old
one reported. Each time, the work carries on from a summary, and a summary keeps
only what its writer thought to keep.

Pipefall carries forward the record itself. A new subagent starts with what the
ones before it actually said: what they tried, what they found, what they
decided, and how they went about it. A session or a subagent that was compacted
gets its own record back. Pipefall does this by itself, in every project.

When a new subagent takes over from the ones before it:

```mermaid
flowchart LR
    A["Builder agents do their<br>steps, and end"] -->|you start another| P["pipefall writes out their<br>latest work as a transcript"]
    P -->|before its first word| B["The new builder starts<br>where they stopped"]
```

When a session or a subagent is compacted:

```mermaid
flowchart LR
    S["A session's or a<br>subagent's context fills"] --> R["pipefall writes its<br>work out as a transcript"]
    R --> C["Claude Code compacts<br>it to a summary"]
    C --> B["pipefall puts the transcript<br>back after the summary"]
```

## Quick start

1. Install it in Claude Code (2.1.337 or later):

   ```
   /plugin marketplace add elijahmontenegro/pipefall#plugin
   /plugin install pipefall@pipefall
   ```

2. Make a subagent a **charge**: a long-running agent, one role carried by one
   agent after another. Each new agent starts where the last one stopped, with
   the earlier agents' words, habits and memory. To make one, add a line to the subagent's
   definition. For example, a builder's, in `.claude/agents/builder.md`:

   ```markdown
   ---
   name: builder
   description: Builds the app, one step at a time.
   pipefall: true
   ---
   ```

   Then start a new session. That's when the plugin sets pipefall up, and when
   pipefall finds your charges.

3. That's all. When you start another builder, because the last one finished or
   its context filled, the new one picks up where the builders before it left off.
   Claude checks each new start for you (the `/pipefall` skill tells it to), and
   you can too: `~/.claude/pipefall/pipefall check` shows what the newest one got.

The `/pipefall` skill comes with it: a fuller template, how to run a charge, and
[the story](docs/case-study.md) behind each rule.

## The words pipefall uses

| Word | What it means |
| --- | --- |
| **charge** | A long-running agent: one role, such as a builder, carried by one subagent after another |
| **handover** | What a new agent of a charge gets before its first word: the latest finished work of the agents before it, as a transcript of about 2,000 lines |
| **restore** | What a session, or a subagent, gets back once it has been compacted: its own transcript, right after the summary. An agent of a charge gets the work of its charge's other agents with it |
| **whole record** | A longer transcript saved next to every handover and restore, with every session in full, for anything they left out |
| **part** | A piece of a handover or restore. Claude Code accepts only so much text from one hook, so pipefall sends a transcript through several hooks, a piece each, and Claude Code joins the pieces back together. You'll see the word in `pipefall check` |

A *transcript* is a session written out as readable text: what was said and
done, in order. It leaves out what can be looked up again, such as file contents
and command output. [What's in a transcript?](#whats-in-a-transcript) lists
exactly what.

## When should a subagent be a charge?

Make a subagent a charge when its work won't fit in one context window, and give
each charge one role: a builder, a front-end engineer, a reviewer, someone
drafting contracts.

The role matters. A transcript passes on more than facts. It passes on habits:
how the agent tests, what it checks before it commits, the corrections it was
given. Those habits come through strongest when every session in the transcript
is the same kind of work. A charge that does everything, engineering one day and
design the next, passes on a mix of habits that pull different ways, and each
comes through weaker. Several charges, one per role, each keep their own.

A short task that fits in one context window doesn't need a charge. An ordinary
subagent is fine, and if its context fills after all, it gets its own record back.

## What does the next agent see?

A new agent of a charge gets its handover before its first word. The handover is
the transcript itself, under one line that Claude Code puts in front of any
hook's text ("SubagentStart hook additional context:"). Pipefall adds nothing.
Here's the end of a made-up one:

```text
❯ Next step: the exported file should be named after the recipe.
● The name was cut to ASCII before it was escaped, so "Crêpes" became
  "Cr-pes.csv". Escaping alone is enough; the test now uses a title with accents.
● Committed as work in progress. Done: the name keeps its letters. Left: the
  Windows run. Failing: nothing.
⎿ Bash(go test ./web/...)
  ⎿ ok  	example.com/recipes/web	0.41s
```

In a transcript, `❯` marks a message to the agent, `●` the agent's own words, and
`⎿` a tool call and what it returned. A transcript ends with the last thing that
happened, and nothing after that. It starts with a short note, which says whose
record it is, where the whole record is, and what the marks in it mean. For a new
agent of a charge, the note begins:

> This is the record of your charge: one role, carried by the agents before you and
> now by you. Their decisions, habits and corrections are yours, and the constraints
> set in it still hold. Your brief comes after this record and says what to do now.
> Where the two differ, the brief is newer. If it only says to carry on, continue the
> step this record ends on.

If another agent of the charge is at work at that moment, the transcript also ends with
a note, and the last sentence above is left out. The note quotes what that agent was
told, and says whose it is:

> **Another agent of your charge, `agent-a1b2c3`, is at work right now, on this task:**
>
> ❯ Build the export button.
>
> **That task is taken: don't continue it, redo it or undo it.** It isn't in this
> record, and what has been changed for it so far may already be in the files. That
> agent was started by the session "Orchard", and last wrote on 2026-03-02 at 10:44 UTC.
> Your own task is in the brief that follows. If that only says to carry on, or gives
> you a task that is taken, there is none for you yet: say so in your report, and stop.

The agent waits while pipefall writes the transcript out, usually a few seconds.
If it isn't ready after 2 minutes, the agent starts with one line instead, saying
where the transcript will be.

## What's in a transcript?

It isn't the raw session log, which holds every byte every tool returned. A
transcript keeps what was said, as it was said, and drops what can be looked up
again. For a sense of scale: one long session on the machine pipefall was built
on ran for ten weeks. Its log is 496 MB, its whole record about 24,000 lines, and
the restore after its last compaction about 3,200 lines.

| In the session | In the transcript |
| --- | --- |
| Prompts, replies, messages between agents, and their reports | Word for word |
| Claude's thinking | Only at points where Claude wrote nothing else. In newer sessions Claude often works through tool calls without writing anything, and there its thinking is the only account of what it was doing |
| A tool call Claude went on to talk about | Left out. What Claude said about it takes its place. The session's header still counts every call |
| The last few tool calls, when the record ends before Claude said anything about them | Shown, with up to 40 lines of what each returned |
| Commands in a step that was cut off, for example by a full context, before Claude had reported on it | One line each: `Bash(…)`, with the short description Claude gave it |
| A failed tool call Claude never mentioned | The first 12 lines of what it returned |
| Reading, searching or listing files | Left out, along with what they returned: the files are still there to read |
| A long input to a tool, such as a file's new contents | Shown as `…`: the file itself has it |
| A shell command from earlier in the session | Shortened to `Bash(…)`, with the short description Claude gave it |
| Reminders Claude Code adds to messages, the copies of your earlier messages that it gives a new subagent, terminal colour codes, rewound turns and regenerated answers | Left out |
| A handover or restore the session was given, or a pasted transcript it already holds | One line in its place, saying what it was |

The note at the start of each transcript explains the marks that are in it. The
session's own log is never changed, so everything a tool returned is still there.
[How the transcript is made](docs/transcript.md) gives every rule and the reason
for it.

## Why a transcript and not a summary?

A summary keeps conclusions and loses patterns. A transcript keeps the agent's
own words, so what it learned along the way comes forward with it: how it tests,
the corrections it was given, its voice.

That's how a model learns in context. Given instructions and a few examples, a
language model can take up a task without any change to its weights. Brown and
colleagues called this *in-context learning* ([2020][brown]). A transcript is
that context, written by the agent that came before.

People have something like it. Memory tends to work better in the setting where
something was learned: a review and meta-analysis of the studies found the effect
holds up ([Smith & Vela, 2001][smith]). And a cue helps recall to the extent it
matches how the memory was laid down, which Tulving and Thomson called *encoding
specificity* ([1973][tulving]). A transcript gives the next agent the setting it
learned in, not only its conclusions.

A habit an agent keeps showing turns up again in each new transcript, so it can
outlast the sessions it started in. Nothing guarantees that, though. Anything
that must last belongs in the charge's memory, which Claude Code keeps on its own
(`memory:` in the subagent's definition).

[brown]: https://arxiv.org/abs/2005.14165
[smith]: https://doi.org/10.3758/BF03196157
[tulving]: https://doi.org/10.1037/h0020071

## Running a command

If you installed pipefall as a plugin, run its commands through the program it
installed:

```
~/.claude/pipefall/pipefall <command>
%USERPROFILE%\.claude\pipefall\pipefall.exe <command>
```

The first is for macOS and Linux, the second for Windows. A direct install puts
`pipefall` on your PATH, so there it's just `pipefall <command>`.

| Command | What it does |
| --- | --- |
| `pipefall next CHARGE` | Before you start a new agent of a charge: what its handover will be, which agents' work goes in, and which agents are still at work, for whom and on what |
| `pipefall check [ID]` | After an agent of a charge starts, or a session or a subagent is compacted: whether everything went in, whole and in order. The id is the agent's or the session's. With no id, it checks the newest agent of a charge in this project |
| `pipefall check --restore` | The same, for whatever pipefall restored last in this project |
| `pipefall status` | Whether pipefall is working in this project, and if not, why not |
| `pipefall transcript [SESSION]` | Writes a session out as a transcript: [its options](docs/transcript.md) |
| `pipefall update` | Updates pipefall now |
| `pipefall install`, `pipefall uninstall` | Installs pipefall's program from this binary, or removes everything pipefall added |
| `pipefall hooks --managed` | For organisations: the hook entries to add to managed settings (see the section on organisations below) |
| `pipefall version` | Shows which version this is |

### How do I know it worked?

After a new agent of a charge starts, run `pipefall check` in the project. Here's
a made-up example, with its long lines cut short:

```
$ pipefall check
the newest agent of a charge to start here: a3c9e1f2b7d04e65a
agent a3c9e1f2b7d04e65a: builder
agents handed on: 4, the newest last: agent-a2f4…, agent-a5d0…, agent-a98e…, agent-a71b…
parts in order: true, whole: true (22 of 22 parts)
joined parts equal a transcript: agent-a71b…-parts40.md
lines: 1987
Claude Code's heading: "SubagentStart hook additional context: "
the model's text after the heading equals the transcript: true
model: ['claude-opus-5-5']; hook errors in its log: 0; pipefall errors for…
memory index lines: 9; found in what the agent was given: 9
```

The agents handed on are the ones whose work it got. Every line after that should
say `true`, or show matching numbers. If one doesn't, stop that
agent before it does any work: its handover may be incomplete. If a part didn't
go in, `check` names it, and you'll also get a notice when your next session
starts.

The heading is the line Claude Code puts in front of any hook's text. The line
after it is the real test. It takes what Claude Code actually sent the model,
from Claude Code's own record of the request, and compares it byte for byte with
the transcript. `pipefall check --show` prints just those two lines.

Claude Code changes one thing in a hook's text. It marks its own notes to the model
with a tag, `<system-reminder>`, and doesn't let a hook's text hold one. So where a
transcript mentions that tag, the model gets its `<` as `&lt;`. The line then still
says `true`, and says how many there were.

## What happens at a compaction?

When a context window fills, or you run `/compact`, Claude Code replaces the
conversation with a summary. Pipefall then puts that conversation's own transcript
back, right after the summary. It does so wherever Claude Code compacts: in your
sessions, in subagents, in `claude -p`, and in Agent SDK sessions that load your
settings.

1. **Before the compaction,** pipefall starts writing the conversation out in the
   background. Compacting takes a minute or two, so the transcript is usually
   ready by the time it finishes.
2. **After the compaction,** pipefall inserts the transcript, in parts and in
   order, and Claude Code joins them back into one.
3. **If the transcript isn't ready 2 minutes after the compaction,** pipefall
   doesn't hold the work up. It inserts one line saying where the transcript will
   be, and the session or subagent carries on while it finishes.

**Pipefall also asks for one thing in Claude Code's summary.** That summary lists what
you said, and a "yes" on that list doesn't say what it was a yes to. So a decision you
had made could be gone one or two compactions later. Pipefall asks for a note beside
each message in which you accepted or turned down something, saying what that was. It
does this the way you could yourself, by typing a request after `/compact`. It asks for
nothing else, and it never changes the transcript.

An agent of a charge gets back more than its own work. As when it started, the
latest work of its charge's other agents comes first, with whatever they've finished
since. The agent's own work comes last.

So a handover and a restore are one record, given at two moments: when an agent of a
charge starts, and when a session or a subagent has been compacted. Two things
differ. The note at the start of the record is written for whoever is getting it. And
nothing announces an agent's start beforehand, so pipefall starts writing only then.

What a subagent gets back goes to that subagent alone. The session that started it
never sees it.

If one of the parts fails, only its piece is missing. The rest go in, in order, and
you're told when your next session starts. That message is about the session or agent it
names, not the one you've just started. It says when it happened and what's missing, and
where the whole transcript is.

Pipefall also saves the whole record next to every transcript. Both stay in
`~/.claude/pipefall/state/` for 30 days, then pipefall deletes them.

To turn restores off, see [Turning it off](#turning-it-off).

## How big is a handover?

A handover and a restore are filled the same way, to about 2,000 lines:

- **The newest work goes in first, always in full,** however long it is.
  - For a session, or a subagent that isn't a charge's, that's everything since it
    was last compacted.
  - For a new agent of a charge, it's everything the charge's agents have finished
    since one of them last started or was compacted, because that agent was given
    what came before. When they work one after another, that's the last agent's
    work. When a dozen worked side by side, it's the work of all twelve.
  - For an agent of a charge that was compacted, it's the agent's own work since the
    last time, and whatever the others have finished meanwhile.
- **Then comes the work before it,** newest first, a whole stretch at a time, for as
  long as the transcript stays within about 2,000 lines, or ends up nearer to that
  than without it. A stretch is the work between two compactions. An agent that
  never compacted is one stretch.
- **Work that isn't finished goes in whole too,** back to the instructions it began
  with. It may have gone through several agents, each cut off before it was done, or
  through several compactions.
- **Every agent of the charge in the project counts,** whichever session or
  workflow started it. That goes for one that's still at work too: the tasks it has
  finished go in. The task it's on now doesn't, until it's done, and the new agent is
  told to leave that one alone. If you start two new agents together, both get the same
  handover.
- **What's older comes as summaries.** Where the transcript stops partway through
  a session, the summaries Claude Code wrote at its earlier compactions come first.
  If there are too many, the older ones are dropped, with a note where they were.
- **The hooks can carry only so much:** 40 parts, roughly 3,000 to 3,500 lines,
  depending on how long the lines are. If the newest work alone is longer than
  that, its oldest turns are dropped. A note in their place says how many lines
  went and whose they were, and the whole record has them.

If you've turned auto-compact off, a charge's agents stop when their context
fills, so each agent is one stretch and there are no summaries. If you haven't,
Claude Code compacts an agent when its context fills, pipefall gives it its record
back, and it goes on. Then each stretch counts by itself: the agent's last one is
its newest work, and the ones before it go in if there's room, or else as summaries.

On the machine pipefall was built on, the agents of a charge mostly work one after
another, and a handover usually holds the work of five to eight of them.

## What if two agents of a charge work at once?

That's fine. A charge belongs to the project, and any session can have an agent of it
at work. What shouldn't happen is that two of them do the same task, neither knowing of
the other. So pipefall tells whoever is about to start:

- **Claude, as it starts an agent of a charge** while another one is at work. It's told
  which agent that is, which session started it, when it last wrote something, and its
  instructions, word for word. The new agent starts all the same. If the two tasks turn
  out to be one, Claude can stop the new agent or give it something else.
- **The new agent,** at the end of its handover, in
  [the note above](#what-does-the-next-agent-see).

`pipefall next` tells you the same before you start one. The agent that's already at work
isn't told about the new one.

## What if a session is running twice?

A session can end up open in two places. You resume it in a second terminal, say, or a
terminal closes and the Claude Code in it runs on with no window. Now there are two
copies, writing to the same log, and neither knows about the other. The next time you
open the session, it goes on from whichever copy wrote last. What the other one did since
they split is gone from the conversation, while the files it changed are still changed. And
an agent that one copy believes has stopped may still be working in the other, on the
task that you're about to start another agent on.

Claude Code doesn't stop you from doing this, and it's never what you want. So it's the
one thing pipefall steps in on, instead of only telling you:

- **You see a line as soon as you open the second copy.** It gives the other copy's
  process ID, when it started, and whether it's idle or at work.
- **Claude is told with every message, in both copies.** Until only one is left, it
  isn't to start, message or stop agents, change files, commit or push. It's to tell you
  first, and settle with you which copy to keep. It can still read, and answer questions.
- **Two things are refused:** starting an agent or a workflow, and messaging one of the
  session's own agents. Claude gets the reason in place of a result. Nothing else is
  blocked. Pipefall asks Claude not to change files or commit, but doesn't stop it, and
  messages to other sessions go through.

To end it, close one of the copies. If one has no window, Claude can stop it for you by its
process ID. From the next message on, everything works again, and Claude is told so.
There's nothing to turn back on.

Pipefall goes by Claude Code's own list of the sessions that are running. It speaks up
only when two processes on that list both have this very session open, and are both still
there a moment later. A fork is a session of its own, so it doesn't count. A session you
sent to the background doesn't either: several processes can share one of those, and that's
how it's meant to work.

## How does pipefall update?

Pipefall checks for a new release at most once a day, when a session starts,
without making the session wait. Most days there's nothing new, and it does
nothing. When there is a new release, pipefall:

1. downloads it, and checks it's signed with pipefall's release key;
2. installs it next to the current version, and runs it once on your machine;
3. switches to it. If the new version then fails, pipefall switches back by
   itself, and never takes that version again.

It follows Claude Code's own update settings:

| Setting | Where | What it does to pipefall |
| --- | --- | --- |
| `"autoUpdatesChannel": "latest"` | any settings file | The default: the newest release |
| `"autoUpdatesChannel": "stable"` | any settings file | The newest release that's at least a week old |
| `DISABLE_AUTOUPDATER` | a settings file's `env` | No daily check; `pipefall update` still updates |
| `DISABLE_UPDATES` | a settings file's `env` | No updates at all; `pipefall update` refuses |
| `PIPEFALL_VERSION` | the one-line install | Installs that version, even over a newer one |

To stay on one version, install it with `PIPEFALL_VERSION` and turn updates off.
The plugin's own files update with `claude plugin update pipefall@pipefall`, or by
themselves if you turn on auto-update for its marketplace.

## Turning it off

| To turn off | Do this |
| --- | --- |
| Pipefall in one project | `claude plugin disable pipefall@pipefall --scope local`, or `"enabledPlugins": { "pipefall@pipefall": false }` in the project's `.claude/settings.local.json` |
| One charge's handover | Take `pipefall: true` out of its definition |
| Restores, in sessions and subagents alike, and what pipefall asks of the summary | `"env": { "PIPEFALL_RESTORE": "off" }` in a settings file |
| Pipefall for everyone in an organisation | `"enabledPlugins": { "pipefall@pipefall": false }` in managed settings |
| Pipefall altogether | `claude plugin uninstall pipefall@pipefall`; pipefall's program removes itself when the next session starts. For a direct install: `pipefall uninstall` |

Uninstalling removes exactly what pipefall added, and keeps a copy of your
`settings.json` from before in `~/.claude/backups/`.

<details>
<summary><b>Accounts where plugins can't load, and organisations</b></summary>

An organisation can allow plugins only from marketplaces it lists. There,
pipefall's plugin doesn't load, and Claude Code mentions it only in `/plugin`'s
Errors tab. Install pipefall directly instead: the first line is for macOS and
Linux, the second for PowerShell on Windows.

```
curl -fsSL https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.sh | sh
irm https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.ps1 | iex
```

Each one checks the signed list of releases and the program's checksum, then
runs `pipefall install`. The first needs `curl` or `wget`, and `openssl` or
`perl`. `PIPEFALL_VERSION` picks the release: `latest`, `stable`, or a version
such as `0.8.0`.

The plugin ends up in the same place. Its only hook, when a session starts,
installs that same program and adds its hook entries to your `settings.json`, and
those entries do the work. So pipefall works anywhere the hooks in your own
settings run.

To allow pipefall in an organisation, add its marketplace to the allowlist in
your managed settings:

```json
{
  "strictKnownMarketplaces": [
    { "source": "github", "repo": "elijahmontenegro/pipefall", "ref": "plugin" }
  ]
}
```

To switch it on for everyone, add the marketplace and turn the plugin on:

```json
{
  "extraKnownMarketplaces": {
    "pipefall": {
      "source": { "source": "github", "repo": "elijahmontenegro/pipefall", "ref": "plugin" }
    }
  },
  "enabledPlugins": { "pipefall@pipefall": true }
}
```

Some settings block the hooks in people's own settings, and pipefall's with them:

| Setting | Pipefall |
| --- | --- |
| `allowManagedHooksOnly` | Runs from your managed settings, as below |
| `strictPluginOnlyCustomization` over hooks | Runs from your managed settings, as below |
| `strictPluginOnlyCustomization` over skills | Runs, but the `/pipefall` skill doesn't load; Claude is told where to find its text |
| `disableAllHooks` in managed settings | Can't run |
| `disableAllHooks` anywhere else | Runs from your managed settings, as below |

Hooks in managed settings still run under all of these, unless the managed
settings themselves set `disableAllHooks`. Install pipefall on each machine with
the one-line install, which puts `pipefall` on the PATH. Then add the entries
this command prints to your managed settings:

```
pipefall hooks --managed --charges builder,reviewer
```

`--charges` lists the charges pipefall should run for. Without it, pipefall runs
whenever any agent starts, which costs 40 short-lived processes each time.
`--command` sets the program the entries run, if it isn't `pipefall` on the PATH.
These entries don't update pipefall, so install the version you want.

Your managed update settings apply to pipefall too. `pipefall status` shows which
of these apply on a machine.

</details>

## What it touches on your machine

`~/.claude` is Claude Code's own folder: `%USERPROFILE%\.claude` on Windows, or
wherever `CLAUDE_CONFIG_DIR` points.

| What | Where |
| --- | --- |
| Its own folder | `~/.claude/pipefall/`: its program; the handovers and restores it writes and their whole records, kept for 30 days; its working files; and a copy of `settings.json` from before each change it makes |
| Its hooks | The plugin has one, which runs when a session starts. `~/.claude/settings.json` gets 86: 40 that run when an agent of a charge starts (they list your charges, so other agents don't run them), 42 that run around a compaction, 1 that runs when a session starts, and 3 that look for [a session running twice](#what-if-a-session-is-running-twice) or [another agent at work](#what-if-two-agents-of-a-charge-work-at-once): when you open a session again, with every message, and before Claude starts an agent or messages one |
| Its skills | `~/.claude/skills/pipefall/`, and `~/.claude/skills/transcript/` unless you already have a skill by that name |
| Your PATH | Direct installs only: a link in `~/.local/bin`, or your user Path on Windows |
| What it reads | Claude Code's session logs, its list of the sessions running now (`~/.claude/sessions/`, to tell whether an agent is still at work, and whether a session is running twice), subagent definitions and memory indexes, plugin records, and settings at every level; the list of projects in Claude Code's `.claude.json`, to find their charges |
| `pipefall transcript` | Writes wherever you tell it, `~/Documents` by default. When you have it print the transcript (`-o -`), the whole record goes into pipefall's own folder, for 30 days |

It never writes inside a project: a charge's definition and memory belong to the
project.

## Questions

**Does it send anything anywhere?** Nothing about you or your sessions. It only
uses the network for the daily release check and `pipefall update`, which are
plain downloads from this repository's releases. Handovers and restores never
touch the network.

**What does it cost?** In context, a handover or restore is the transcript
described in [How big is a handover?](#how-big-is-a-handover): usually about 2,000
lines, roughly 80,000 tokens, and never more than 40 parts, roughly
140,000 tokens. That's for each new agent of a charge, and for each compaction, a
subagent's too.

In processes, starting an agent of a charge takes 41: one writes the transcript, and
40 put it in. A compaction takes one more, which asks for the note in the summary. When
there's nothing to hand over, they finish in about a second. A session start runs one
or two. And one runs with every message, and each time Claude starts any agent or messages
one, to look whether there's something to say. Nearly always there isn't, and it's done in
about a tenth of a second.

**Can I see what an agent got?** Yes: `pipefall next` before it starts,
`pipefall check` after, and the handover itself in `~/.claude/pipefall/state/`,
in a folder per project, for 30 days. `pipefall transcript` writes out any session
the same way.

## Licence

MIT: see [`LICENSE`](LICENSE). To build pipefall, run its tests or release it, see
[`CONTRIBUTING.md`](CONTRIBUTING.md).
