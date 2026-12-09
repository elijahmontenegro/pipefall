# pipefall

[![tests](https://github.com/elijahmontenegro/pipefall/actions/workflows/test.yml/badge.svg)](https://github.com/elijahmontenegro/pipefall/actions/workflows/test.yml)

Keeps Claude Code work going when a context runs out.

When a subagent's context window fills, it stops. The session that started it
then briefs the next one: instructions, and its own summary of what the last one
did. When a session's own context window fills, Claude Code compacts it into a
summary. Either way, what carries forward is a summary, holding only what its
writer kept: the session, briefing second-hand from what the last agent reported,
or Claude, cutting a whole session down to a page.

Pipefall carries forward the record itself. The next subagent starts with its
predecessors' own words — what they tried, found and decided, and how they
worked — and a compacted session gets its own record back. It does this by
itself, in every project.

When a long-running subagent stops:

```mermaid
flowchart LR
    A["Builder agent 1 works<br>until its context is full"] -->|it stops| P["pipefall renders its last<br>sessions as a transcript"]
    P -->|before its first word| B["Builder agent 2 starts<br>where agent 1 stopped"]
```

When a session compacts:

```mermaid
flowchart LR
    S["A session's<br>context fills"] --> R["pipefall renders the<br>session as a transcript"]
    R --> C["Claude Code compacts<br>it to a summary"]
    C --> B["pipefall puts the transcript<br>back after the summary"]
```

## Quick start

1. Install it in Claude Code (2.1.337 or later), then run `/reload-plugins`:

   ```
   /plugin marketplace add elijahmontenegro/pipefall#plugin
   /plugin install pipefall@pipefall
   ```

2. Make a subagent a **charge**: a long-running agent, one role carried by one
   agent after another. Each new agent starts where the last stopped, with its
   predecessors' words, habits and memory. Add one line to its definition. As an
   example, a builder's, in `.claude/agents/builder.md`:

   ```markdown
   ---
   name: builder
   description: Builds the app, one step at a time.
   pipefall: true
   ---
   ```

   Pipefall adds a new charge to its hooks when a session starts, so start one.

3. That's all. When a builder's context window fills and you start another
   builder, it picks up where the last one left off. Claude checks each start for
   you, as the `/pipefall` skill says, and you can too:
   `~/.claude/pipefall/pipefall check` shows what the newest one got.

The `/pipefall` skill comes with it: a fuller template, how to run a charge, and
[the case](docs/case-study.md) behind each rule.

## The words pipefall uses

| Word | What it means |
| --- | --- |
| **charge** | A long-running agent: one role, such as a builder, carried by one subagent after another |
| **handover** | What a new agent of a charge is given before its first word: its predecessors' last sessions, as a transcript |
| **restore** | What a compacted session is given back after the summary: its own transcript |
| **whole record** | The full transcript written beside a handover or a restore: every session word for word, for anything they leave out |
| **part** | One labelled piece of a handover or a restore, since Claude Code takes only so much from a hook at once |

A *transcript* is a session written out to read: prompts, replies, tool calls and
what failed, in order.

## When should a subagent be a charge?

Make a subagent a charge when its work outlasts one context window, and give
each charge one role: a builder, a front-end engineer, a reviewer, someone
drafting contracts.

The role is the point. What carries forward in a transcript is more than facts:
it's habits — how this agent tests, what it checks before it commits, the
corrections it took on. Those habits are strongest when every session in the
transcript is the same kind of work. A charge that does everything, engineering
one day and design the next, hands on a mix of habits that pull different ways,
and each is weaker for it. Several charges, one per role, each keep their own.

A short task that fits in one context window doesn't need a charge: an ordinary
subagent is fine.

## What does the next agent see?

A new agent of a charge gets its handover before its first word, in parts. The
end of a made-up one:

```text
[The transcript of the agent of your charge before you, part 7 of 7]
❯ Next step: the exported file should be named after the recipe.
● The name was cut to ASCII before it was escaped, so "Crêpes" became
  "Cr-pes.csv". Escaping alone is enough; the test now uses a title with accents.
● Committed as work in progress. Done: the name keeps its letters. Left: the
  Windows run. Failing: nothing.
⎿ Bash(go test ./web/...)
  ⎿ ok  	example.com/recipes/web	0.41s
[Claude Resuming...]
```

In a transcript, `❯` is a message to the agent, `●` the agent's words, and `⎿` a
call and what it returned. The handover's first part says how to read the rest,
and where its whole record is.

## Why a transcript and not a summary?

A summary keeps conclusions and loses patterns. A transcript carries the agent's
own words, so what it learned in context comes forward with it: how it tests, the
corrections it took on, its voice.

That is how a model learns in context. Given instructions and a few examples in
its context, a language model takes up a task with no change to its weights: what
Brown and colleagues call *in-context learning* ([2020][brown]). A transcript is
that context, written by the agent before.

People have something like it. Recall tends to be better in the setting where
something was learned: a review and meta-analysis of the studies found the effect
reliable ([Smith & Vela, 2001][smith]). And a cue helps recall to the extent it
matches how the memory was stored, which Tulving and Thomson called *encoding
specificity* ([1973][tulving]). A transcript gives the next agent the setting it
learned in, not only what it concluded.

A tendency each agent keeps acting out carries itself forward past the sessions it
began in, but nothing guarantees it. What must last goes in the charge's memory,
which Claude Code keeps by itself (`memory:` in the subagent's definition).

[brown]: https://arxiv.org/abs/2005.14165
[smith]: https://doi.org/10.3758/BF03196157
[tulving]: https://doi.org/10.1037/h0020071

## Running a command

Where pipefall came as a plugin, run a command through pipefall's installed
program:

```
~/.claude/pipefall/pipefall <command>
%USERPROFILE%\.claude\pipefall\pipefall.exe <command>
```

The first is for macOS and Linux, the second for Windows. A direct install puts
`pipefall` on your PATH, so there it's just `pipefall <command>`.

| Command | What it does |
| --- | --- |
| `pipefall next CHARGE` | Before you start a new agent of a charge: what its handover will be, and why |
| `pipefall check [AGENT_ID]` | After: whether it started with its handover, whole and in order. With no id, the newest agent of a charge to start in this project |
| `pipefall check --restore [SESSION_ID]` | After a session compacts: whether its restore went in as it should. With no id, the session pipefall restored last here |
| `pipefall status` | Whether pipefall does the work in this project, and if not, why |
| `pipefall transcript [SESSION]` | Writes a session out as a transcript: [its options](docs/transcript.md) |
| `pipefall update` | Updates pipefall now |
| `pipefall install`, `pipefall uninstall` | Installs pipefall's program from this binary, or takes out everything pipefall put in |
| `pipefall hooks --managed` | For an organisation: the hook entries to add to its managed settings, as the part on organisations below says |
| `pipefall version` | Says which version this is |

### How do I know it worked?

After a new agent of a charge starts, run `pipefall check` in the project. A
made-up start, its long lines cut:

```
$ pipefall check
the newest agent of a charge to start here: a3c9e1f2b7d04e65a
agent a3c9e1f2b7d04e65a: builder
budget: about 150,000 tokens, a quarter of the 600,000 tokens agent-a71b…
parts in order: true, whole: true (24 parts, labelled of [24])
joined parts equal a transcript: agent-a71b…-last3.md
lines: 1612; ends at the resume line: true
model: ['claude-opus-5-5']; hook errors in its log: 0; pipefall errors for…
memory index lines: 9; found in what the agent was given: 9
```

Every line should hold. If one doesn't, stop that agent before it works on a
handover in doubt.

## What happens when a session compacts?

When a session's context window fills, or you run `/compact`, Claude Code replaces
the conversation with a summary. Pipefall's restore puts the session's own
transcript back right after.

1. **Before the compaction,** pipefall starts writing the session out in the
   background: its earlier summaries, then its recent stretch word for word,
   about 2,000 lines at most, the oldest summaries left out first.
   Compacting takes a minute or two, so the transcript is usually ready when it
   ends.
2. **After the compaction,** pipefall inserts the transcript in parts, in order.
   If it's larger than about a quarter of what the session held (or of 200,000
   tokens), the first part and the newest parts that fit go in, and the first
   part says where the rest is.
3. **If the transcript isn't ready 2 minutes after the compaction,** pipefall
   doesn't hold your session up. It inserts one line saying where the transcript
   will be, and the session carries on while it finishes.

Beside the transcript, pipefall writes its whole record. Both stay in
`~/.claude/pipefall/state/` for 30 days, then pipefall deletes them.

Subagents are skipped (a charge's agents get their handover instead), and so are
`claude -p` and the Agent SDK. To turn the restore off, see
[Turning it off](#turning-it-off).

## How big is a handover?

| Knob | Where | Default | What it sets |
| --- | --- | --- | --- |
| `pipefall-sessions: N` | a charge's definition | 3 | How many of its last sessions a handover renders |
| `pipefall-share: 0.4` | a charge's definition | 0.25 | The share, above 0 and at most 1, of what the agent before held that a handover may take |
| The transcript's length | — | about 2,000 lines | How long a handover's or a restore's transcript runs; fixed |
| The restore's share | — | 0.25 | The share of what a session held before it compacted that its restore may take; fixed |
| `PIPEFALL_RESTORE: off` | a settings file's `env` | on | Turns the restore off |

A handover is the smaller of two things: its transcript, about 2,000 lines at
most, and its share of what the agent before held. Longer transcripts fill a
context window fast. The renderer keeps a transcript near 2,000 lines by leaving
out older compaction summaries; a stretch it can't shorten, such as a session
that never compacted, is word for word, and the share bounds it.

What an agent held is what its last reply was given, by the usage Claude Code
records. Where an agent or a session held less than 200,000 tokens, the smallest
context window of current Claude models, the share is of 200,000: one that
finished early held little, though the next has room. Where no usage is recorded,
the share is of 200,000 too. A part is about 2,250 tokens, and a handover or a
restore has room for 64: enough for a 2,000-line transcript of long lines to go
in whole. An invalid share (not above 0 and at most 1) counts as the default,
with a line in pipefall's `errors.log`.

## How does pipefall update?

Pipefall checks for a new release at most once a day, when a session starts,
without making the session wait. Most days there's nothing new, and it does
nothing. When there is a new release, pipefall:

1. downloads it, and checks it's signed with pipefall's release key;
2. installs it beside the current version, and runs it once on your machine;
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
| The restore | `"env": { "PIPEFALL_RESTORE": "off" }` in a settings file |
| Pipefall for everyone in an organisation | `"enabledPlugins": { "pipefall@pipefall": false }` in managed settings |
| Pipefall altogether | `claude plugin uninstall pipefall@pipefall`; pipefall's installed program removes itself at the next session start. A direct install: `pipefall uninstall` |

Uninstalling takes out exactly what pipefall put in, and leaves a copy of
`settings.json` from before in `~/.claude/backups/`.

<details>
<summary><b>Accounts where plugins can't load, and organisations</b></summary>

An organisation can allow plugins only from the marketplaces it lists. There,
pipefall's plugin doesn't load, and Claude Code says so only in `/plugin`'s
Errors tab. Install pipefall directly instead, with the first line on macOS and
Linux, or the second in PowerShell on Windows:

```
curl -fsSL https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.sh | sh
irm https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.ps1 | iex
```

Each checks the signed list of releases and the binary's checksum, then runs
`pipefall install`. The first needs `curl` or `wget`, and `openssl` or `perl`.
`PIPEFALL_VERSION` picks the release: `latest`, `stable`, or a version such as
`0.3.0`.

The plugin works the same way. Its one hook, at a session's start, installs that
same program and puts its hook entries in your `settings.json`, and those do the
work. So pipefall works wherever your own settings' hooks run.

To allow pipefall in an organisation, add its marketplace to the allowlist in
your managed settings:

```json
{
  "strictKnownMarketplaces": [
    { "source": "github", "repo": "elijahmontenegro/pipefall", "ref": "plugin" }
  ]
}
```

To switch it on for everyone, register the marketplace and turn the plugin on:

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

Some settings lock the hooks in people's own settings, and with them
pipefall's:

| Under | Pipefall |
| --- | --- |
| `allowManagedHooksOnly` | Runs from your managed settings, as below |
| `strictPluginOnlyCustomization` over hooks | Runs from your managed settings, as below |
| `strictPluginOnlyCustomization` over skills | Runs, but the `/pipefall` skill doesn't load; Claude is told where its text is |
| `disableAllHooks` in managed settings | Can't run |
| `disableAllHooks` anywhere else | Runs from your managed settings, as below |

Hooks in managed settings still run under all of these, unless managed settings
themselves set `disableAllHooks`. Install pipefall on each machine with the
one-line install, which puts `pipefall` on the PATH. Then add the entries this
prints to your managed settings:

```
pipefall hooks --managed --charges builder,reviewer
```

`--charges` names the charges whose agents' starts run pipefall. Without it, every
agent's start does, at a cost of 64 short-lived processes each. `--command` names
the program the entries run, if it isn't `pipefall` on the PATH. These entries
don't update pipefall: install the version you want.

Your managed update settings apply to pipefall too. `pipefall status` says which
of these hold on a machine.

</details>

## What it touches on your machine

`~/.claude` is Claude Code's own folder: `%USERPROFILE%\.claude` on Windows, or
wherever `CLAUDE_CONFIG_DIR` points.

| What | Where |
| --- | --- |
| Its own folder | `~/.claude/pipefall/`: its program, the handovers and restores it writes, its working files, and a copy of `settings.json` before each change |
| Its hooks | One in the plugin, at a session's start. In `~/.claude/settings.json`: 64 for each start of an agent of a charge, which name the charges (an agent that isn't one starts none), 65 for a compaction and 1 for a session's start |
| Its skills | `~/.claude/skills/pipefall/`, and `~/.claude/skills/transcript/` if no skill of yours has that name |
| Your PATH | Direct installs only: a link in `~/.local/bin`, or your user Path on Windows |
| What it reads | Claude Code's session logs, subagent definitions and memory indexes, plugin records, and settings at every scope; when it installs or updates, the list of projects in Claude Code's `.claude.json`, to find their charges |
| `pipefall transcript` | Writes where you tell it, `~/Documents` by default |

It never writes in a project: a charge's definition and memory are the project's own.

## Questions

**Does it send anything anywhere?** Nothing about you or your sessions. Its only
network use is the daily check for a release, and `pipefall update`: plain
downloads from this repository's releases. A handover or a restore never touches
the network.

**What does it cost?** In context, a handover is about 2,000 lines at most, about
60,000 tokens, and often less: more fills a context window fast. Within that, it
takes about a quarter of what the agent before held, or of 200,000 tokens if it
held less. An agent that stopped at 600,000 tokens in a 1M context window passes
on its whole transcript; one that stopped at 160,000 in a 200K window, or
finished its task at 40,000, passes on up to 50,000 tokens. A restore takes about
a quarter of what the session held, or of 200,000. `pipefall-share` in a charge's
definition changes the quarter.

In processes, an agent that isn't a charge starts none. An agent of a charge
starts 64, which are done in about a quarter of a second when there's nothing to
hand over. A compaction starts 65, and a session's start one or two.

**Can I see what an agent got?** Yes: `pipefall next` before it starts, `pipefall
check` after, and the handover itself in `~/.claude/pipefall/state/`, one folder
per project. `pipefall transcript` writes out any session the same way.

## Licence

MIT: see [`LICENSE`](LICENSE). To build pipefall, run its tests or release it, see
[`CONTRIBUTING.md`](CONTRIBUTING.md).
