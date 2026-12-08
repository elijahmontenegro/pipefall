# pipefall

[![tests](https://github.com/elijahmontenegro/pipefall/actions/workflows/test.yml/badge.svg)](https://github.com/elijahmontenegro/pipefall/actions/workflows/test.yml)

Keeps Claude Code work going when a context runs out.

When an agent's context fills, it stops, and the next agent you start knows
nothing of what it did. When a session compacts, it keeps only a summary.
Pipefall gives the next agent its predecessors' own words — what they tried,
found and decided — and gives a compacted session its full record back.
It does this by itself, in every project.

When an agent of a charge stops:

```mermaid
flowchart LR
    A["Builder agent 1 works<br>until its context is full"] -->|it stops| P["pipefall renders its last<br>sessions as a transcript"]
    P -->|before its first word| B["Builder agent 2 starts<br>where agent 1 stopped"]
```

When a session compacts:

```mermaid
flowchart LR
    S["A session's<br>context fills"] --> R["pipefall renders the<br>session's own record"]
    R --> C["Claude Code compacts<br>it to a summary"]
    C --> B["pipefall puts the record<br>back after the summary"]
```

## Quick start

1. Install it in Claude Code (2.1.337 or later), then run `/reload-plugins`:

   ```
   /plugin marketplace add elijahmontenegro/pipefall#plugin
   /plugin install pipefall@pipefall
   ```

2. Make an agent a *charge*: a kind of agent whose work outlasts one context.
   Add one line to its definition, here `.claude/agents/builder.md`:

   ```markdown
   ---
   name: builder
   description: Builds the app, one step at a time.
   pipefall: true
   ---
   ```

   Claude Code reads a new definition when a session starts, so start one.

3. That's all. Next time a builder stops and you start another, it picks up
   where the last one left off. Claude checks each start for you, as the
   `/pipefall` skill says, and you can too: `~/.claude/pipefall/pipefall check`
   shows what the newest one got.

The `/pipefall` skill comes with it: a fuller template, how to run a charge, and
[the case](docs/case-study.md) behind each rule.

## What the next agent sees

Before its first word, the new agent is given a *handover*: its predecessors'
last sessions, rendered as a transcript. It arrives in labelled *parts*, since
Claude Code takes only so much from a hook at once. The end of a made-up one:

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

`❯` is a message to the agent, `●` the agent's words, `⎿` a call and what it
returned. The first part says how to read the rest, and where the *whole record*
is: every session word for word, for anything the handover leaves out.

## Why a transcript and not a summary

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
which Claude Code keeps by itself (`memory:` in the definition).

[brown]: https://arxiv.org/abs/2005.14165
[smith]: https://doi.org/10.3758/BF03196157
[tulving]: https://doi.org/10.1037/h0020071

## Commands

Where pipefall came as a plugin, run a command through its own copy:

```
~/.claude/pipefall/pipefall <command>
%USERPROFILE%\.claude\pipefall\pipefall.exe <command>
```

The first is for macOS and Linux, the second for Windows. A direct install puts
`pipefall` on your PATH, so there it's just `pipefall <command>`.

| Command | What it does |
| --- | --- |
| `pipefall next CHARGE` | Before you start an agent of a charge: what it will be given, and why |
| `pipefall check [AGENT_ID]` | After: whether it started with its handover, whole and in order. With no id, the newest agent of a charge to start in this project |
| `pipefall check --restore [SESSION_ID]` | Whether a session's last restore went in as it should. With no id, the session pipefall restored last here |
| `pipefall status` | Whether pipefall does the work in this project, and if not, why |
| `pipefall transcript [SESSION]` | Renders a session as a readable document: [its options](docs/transcript.md) |
| `pipefall update` | Updates now |
| `pipefall install`, `pipefall uninstall` | Puts pipefall's own copy in, or takes out everything it put in |
| `pipefall version` | Says which version this is |

### How do I know it worked?

Run `pipefall check` in the project after the agent starts. A made-up start, its
long lines cut:

```
$ pipefall check
the newest agent of a charge to start here: a3c9e1f2b7d04e65a
agent a3c9e1f2b7d04e65a: builder
budget: about 150,000 tokens, a quarter of the 600,000 tokens agent-a71b…
parts in order: true, whole: true (24 parts, labelled of [24])
joined parts equal a rendering: agent-a71b…-last3.md
lines: 1612; ends at the resume line: true
model: ['claude-opus-5-5']; hook errors in its log: 0; pipefall errors for…
memory index lines: 9; found in what the agent was given: 9
```

Every line should hold. If one doesn't, stop that agent before it works on a
handover in doubt.

## The restore

When a session compacts, by `/compact` or by itself, Claude Code replaces its
history with a summary. Pipefall renders the session just before, and puts the
record back just after: the session's compaction summaries, then its recent
stretch word for word, in labelled parts, in order.

- When that is more than about a quarter of what the session held, or of 200,000
  tokens if it held less, the first part and as many of the newest as fit go in,
  and the first part says where the rest is.
- The whole record is kept for 30 days, in `~/.claude/pipefall/state/`.
- If the record isn't ready within 2 minutes, the session gets one line saying
  where it will be, and goes on.
- Agents are skipped (a charge's agents get their handover instead), and so are
  `claude -p` and the Agent SDK.

## Sizes and knobs

| Knob | Where | Default | What it sets |
| --- | --- | --- | --- |
| `pipefall-sessions: N` | a charge's definition | 3 | How many of its last sessions a handover renders |
| `pipefall-share: 0.4` | a charge's definition | 0.25 | The share, above 0 and at most 1, of what the agent before held that a handover may take |
| The restore's share | — | 0.25 | The share of what a session held before it compacted that its restore may take; fixed |
| `PIPEFALL_RESTORE: off` | a settings file's `env` | on | Turns the restore off |

What an agent held is what its last reply was given, by the usage Claude Code
records. Where an agent or a session held less than 200,000 tokens, the smallest
window of current Claude models, the share is of 200,000: one that finished early
held little, though the next has room. A part is about 2,250 tokens: a handover
has room for 40, a restore for 64.
Where no usage is recorded, a handover takes as many parts as it has room for. An
invalid share (not above 0 and at most 1) counts as the default, with a line in
pipefall's `errors.log`.

## Updating

Pipefall updates its own copy once a day at most, at a session's start, without
making the session wait. A release must be signed with pipefall's release key. A
new version runs on trial: if it fails, the old one takes back over, and that
version is never taken again. It follows Claude Code's own update settings:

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
| Pipefall altogether | `claude plugin uninstall pipefall@pipefall`; its own copy removes itself at the next session start. A direct install: `pipefall uninstall` |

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
`pipefall install`. The first needs `curl` or `wget`, and `openssl` or `perl`. `PIPEFALL_VERSION` picks the release: `latest`, `stable`, or a
version such as `0.3.0`.

The plugin's first start installs that same copy, with hook entries in your
`settings.json`, so pipefall works wherever your own settings' hooks run. Both
fire on every event; the first to claim it does the work, and off means off for
both.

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

| Under | Pipefall |
| --- | --- |
| `allowManagedHooksOnly` | Runs only where you switch it on, as above |
| `strictPluginOnlyCustomization` over hooks | Runs as a plugin where its source is allowed |
| `strictPluginOnlyCustomization` over skills | Runs, but the `/pipefall` skill doesn't load; Claude is told where its text is |
| `disableAllHooks` | Can't run |

Your managed update settings apply to pipefall too. `pipefall status` says which
of these hold on a machine.

</details>

## What it touches on your machine

`~/.claude` is Claude Code's own folder: `%USERPROFILE%\.claude` on Windows, or
wherever `CLAUDE_CONFIG_DIR` points.

| What | Where |
| --- | --- |
| Its own folder | `~/.claude/pipefall/`: its binaries, the renderings it hands over, its working files, and a copy of `settings.json` before each change |
| Its hooks | 106 entries in `~/.claude/settings.json` |
| Its skills | `~/.claude/skills/pipefall/`, and `~/.claude/skills/transcript/` if no skill of yours has that name |
| Your PATH | Direct installs only: a link in `~/.local/bin`, or your user Path on Windows |
| What it reads | Claude Code's session logs, agent definitions and memory indexes, plugin records, and settings at every scope |
| `pipefall transcript` | Writes where you tell it, `~/Documents` by default |

It never writes in a project: a charge's definition and memory are the project's own.

## Questions

**Does it send anything anywhere?** Nothing about you or your sessions. Its only
network use is the daily check for a release, and `pipefall update`: plain
downloads from this repository's releases. A handover or a restore never touches
the network.

**What does it cost in context?** About a quarter of what the agent before held,
or of 200,000 tokens if it held less, and at most 40 parts, about 90,000 tokens.
An agent that stopped at 600,000 tokens in a 1M window passes on up to 90,000;
one that stopped at 160,000 in a 200K window, or finished its task at 40,000,
passes on up to 50,000. A restore takes about a quarter of what the session held,
or of 200,000. `pipefall-share` changes the handover's share.

**Can I see what an agent got?** Yes: `pipefall next` before it starts, `pipefall
check` after, and the rendering itself in `~/.claude/pipefall/state/`, one folder
per project. `pipefall transcript` renders any session the same way.

## Licence

MIT: see [`LICENSE`](LICENSE). To build pipefall, run its tests or release it, see
[`CONTRIBUTING.md`](CONTRIBUTING.md).
