# pipefall

Pipefall keeps work going in Claude Code when a context runs out.

- **A charge's agents carry what the agents before them learned.** A charge is a
  kind of agent whose work runs longer than one agent's context, such as a builder
  taking steps one after another. When an agent of a charge stops (its context
  full, a restart, a usage limit), the next agent of the charge starts with its
  predecessors' last sessions, rendered as a transcript and put in its context
  before its first word.
- **A session's own record comes back after it compacts.** When a session's
  context fills, Claude Code replaces its history with a summary. Pipefall then
  puts the session's own record back, rendered the same way, so what the summary
  left out is still there.

What earlier agents tried, found, decided and left carries forward in their own
words. What they distilled lasts in the charge's memory, which Claude Code keeps by
itself.

## Installing

Pipefall needs Claude Code 2.1.337 or later, and nothing else: it renders
transcripts itself, inside its one binary.

### As a plugin

In a Claude Code session:

```
/plugin marketplace add elijahmontenegro/pipefall#plugin
/plugin install pipefall@pipefall
```

Then run `/reload-plugins`, or start a new session. The plugin's first start sets
up the rest (below), with nothing to answer. From a shell, `claude plugin
marketplace add` and `claude plugin install` take the same arguments.

`#plugin` names the branch the releases write: the plugin as the latest release
built it, with its binaries, as one commit that each release replaces. The
default branch holds the source, which has no binaries until you build them
([Building from source](#building-from-source)). So a full `git clone` of this
repository also fetches the latest build, about 16 MB; `git clone
--single-branch` leaves it out.

### With one line, where plugins can't load

An organisation can allow plugins only from the marketplaces it lists. Where
pipefall's isn't listed, its plugin doesn't load, and Claude Code says so only in
`/plugin`'s Errors tab. On such an account, install pipefall directly.

On macOS or Linux:

```
curl -fsSL https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.sh | sh
```

On Windows, in PowerShell:

```
irm https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.ps1 | iex
```

The script downloads pipefall's list of releases and checks its signature with the
release key it carries. It then downloads the binary for this machine, checks it
against the list, and runs `pipefall install`. `install.sh` needs `curl` or `wget`,
and `openssl` or `perl`.

`PIPEFALL_VERSION` chooses the release: `latest` (the default), `stable` (the
newest that's at least a week old), or a version such as `0.3.0`, which is
installed even over a newer one. A release that has been withdrawn is never
installed.

```
curl -fsSL https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.sh | PIPEFALL_VERSION=stable sh
```

```
$env:PIPEFALL_VERSION = 'stable'; irm https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.ps1 | iex
```

### Registered twice

Pipefall registers itself twice: as the plugin, and in your own Claude Code
settings. The plugin's first start installs pipefall's own copy, which puts hook
entries in your `settings.json`; `pipefall install` does the same without the
plugin. So pipefall keeps working wherever hooks from your own settings run, even
where its plugin can't load.

Both registrations fire on every event. The first to claim an event does the work,
and the other stands down, so nothing is done twice. Nothing is asked and nothing
is announced.

Off means off, for both:

- **For one project:** `claude plugin disable pipefall@pipefall --scope local`
  writes `"enabledPlugins": { "pipefall@pipefall": false }` into the project's
  `.claude/settings.local.json`. Where the plugin isn't installed, that command
  refuses: write the line yourself. `false` in any settings file that applies to a
  project turns pipefall off there.
- **To remove it:** `claude plugin uninstall pipefall@pipefall` removes the plugin,
  and at the next session start the own copy removes itself. Where you installed
  pipefall directly, `pipefall uninstall` removes it. While the plugin is
  installed, its next start puts the own copy back.

Uninstalling takes out exactly what pipefall put in: its settings entries, its
skills, its folder, its PATH entry or link, and any settings list or folder it had
to create, if nothing else is left in it. A copy of `settings.json` from before
goes in `~/.claude/backups/`.

### What goes where

`~/.claude` is Claude Code's own folder: `%USERPROFILE%\.claude` on Windows, or
wherever `CLAUDE_CONFIG_DIR` points.

| What | Where |
| --- | --- |
| Pipefall's own folder | `~/.claude/pipefall/`: each version's binary in `bin/<version>/`; the current one as `pipefall` (`pipefall.exe` on Windows), to run by hand; its working files in `state/`; `settings.json` as it was before each change, in `backups/`; and its record, `install.json` |
| Its hooks | `~/.claude/settings.json`: 106 entries (40 SubagentStart, 65 SessionStart, 1 PreCompact), each running a binary in `~/.claude/pipefall/bin/` |
| Its skills | `~/.claude/skills/pipefall/`, as `/pipefall`; and `~/.claude/skills/transcript/`, as `/transcript`, only where that folder is free or already pipefall's, which a `.pipefall` file in it marks. Where a skill of yours holds the name, pipefall leaves it alone, and `pipefall status` says so. |
| PATH, for direct installs only | macOS and Linux: a link at `~/.local/bin/pipefall`. `pipefall install` says if that folder isn't on your PATH, and touches no shell startup file. Windows: `~/.claude/pipefall` is added to your user Path, for terminals opened after. The plugin never touches PATH. |

## Using it

### Making a charge

A charge is an agent definition whose frontmatter says `pipefall: true`: in a
project's `.claude/agents/<name>.md`, or in `~/.claude/agents/` for every project.
The `/pipefall` skill holds the practice: how to write one from its template
(`~/.claude/skills/pipefall/templates/charge.md`), when to resume an agent and
when to start a new one, what to do after one stops, and how to check a start.
`pipefall-sessions: N` in a definition hands over the last N sessions instead of 3.
A handover takes about a quarter of what the agent before held when it stopped,
as its last reply's usage says: the first part and as many of the newest as fit.
`pipefall-share: 0.4` takes another share of it, above 0 and at most 1.

Claude Code loads a new or changed agent definition only in a session started after
it.

### Commands

Where pipefall was installed directly, `pipefall` is on your PATH. Otherwise run it
as `~/.claude/pipefall/pipefall`.

- `pipefall status`: which registration does the work in this project, and why,
  from Claude Code's own records: whether pipefall is turned off, blocked or locked
  here, where its skill is, and how it updates. `pipefall status DIR` asks about
  another project.
- `pipefall next CHARGE`: before starting an agent of a charge, what it will be
  given: the agent before it, the budget and where it comes from, the sessions,
  how many parts go in, and the last lines.
- `pipefall check AGENT_ID`: after starting one, whether it started as it should.
  `pipefall check --restore SESSION_ID`: whether a session's last restore went in
  as it should.
- `pipefall transcript`: render a session as a document (below).
- `pipefall update`: update now (see [Updating](#updating)).
- `pipefall install`: install pipefall's own copy from this binary. With
  `--exact`, this version goes in even over a newer one.
- `pipefall uninstall`: take out everything pipefall put in.
- `pipefall version`.

### Rendering a transcript

`pipefall transcript` renders a Claude Code session's log as a readable document:
prompts, replies, tool calls and what failed, in order. It is the renderer the
handover and the restore use, so what you render reads as what an agent is given.

```
pipefall transcript
pipefall transcript 7c0ffee0
pipefall transcript 7c0ffee0 --last 3 -o -
pipefall transcript -l
```

With no session named, it renders the newest session of the project you're in.
It writes two files into `~/Documents`, named for the session's title:

- **the document:** a preamble on how to read it, a header for each session, the
  session's compaction summaries standing in for everything before its last
  stretch, then that stretch word for word;
- **the whole record:** every stretch word for word, no summary standing in, for
  anything the document leaves out.

Choosing what to render:

- `session ...`: session ids, the start of one, or paths to `.jsonl` files. Several
  render as one document, oldest first. A claude.ai conversation exported as
  `.jsonl` (in `~/Downloads`, or the folder `CLAUDE_EXPORTS` names) renders by its
  name.
- `-p`, `--project PATH|NAME`: the project's folder, or a fragment of its name.
- `-a`, `--all-projects`: look in every project.
- `-l`, `--list`: list the sessions instead, `--limit N` of them (default 20).
- `--tags`: count the tags in the logs, and say how each is treated.

Where it writes:

- `-o`, `--output DIR|FILE`: a folder to write into, or the document's exact path;
  `-` prints the document.
- `-n`, `--name NAME`: name the document in place of the session's title.

What goes in:

- `--last N`: keep the last N sessions word for word (default 1). Each compaction
  is a boundary; N counts back across the whole document, and from a charge's
  agent on into the agent before it, whose transcript it was handed.
- `--verbose`: every session word for word, every command whole.
- `--no-summaries`: the default's cut, with no summaries in front of it.
- `--rungs N`: keep only the newest N summaries.
- `--cap N`: bring the document to around N lines (default 3000; 0 turns it off)
  by leaving out older summaries, never the recent stretch. `--around N` is the
  same option.
- `--no-tools`: the conversation alone, without calls or their outcomes.
- `--full-commands`: every shell command whole; by default only the last 10
  exchanges keep theirs.
- `--since-gap [DAYS]`: count a silence of DAYS or more (default 7) as a boundary
  too.

```
pipefall transcript 7c0ffee0 -a --verbose -o ~/notes/
pipefall transcript -p orchard --no-tools --rungs 2
pipefall transcript 7c0ffee0 2b1d4c9a -n planting --cap 1500
```

Where pipefall's `/transcript` skill is installed, it says the same for Claude,
and its `docs/transcript.md` says why a transcript holds what it holds.

## The restore

When a session compacts, by `/compact` or by itself, pipefall puts the session's
own record back into its context:

- Before the compaction, it renders the session's log as a person does before
  pasting it in by hand, as `pipefall transcript` does by default: a document of
  the session's compaction summaries, then its recent stretch word for word, with
  the session's whole record saved beside it. An earlier restore is one line in
  it, so restores never nest.
- After the compaction, it inserts that document in labelled parts, in order. When
  the document is longer than about a quarter of what the session held before
  compacting, its first part, which says where the whole record is, goes in with
  as many of the newest parts as fit.
- The whole record stays in `~/.claude/pipefall/state/` for 30 days.
- The few messages the compaction kept word for word are at the end of the
  restored record too: Claude Code records which it kept only once the restore
  has gone in.

It's silent: nothing is shown to you. If the record isn't rendered within 2
minutes of the compaction, the session gets one line saying where it will be, and
goes on.

It skips agents (a charge's agents get their handover instead) and non-interactive
sessions: `claude -p` and the Agent SDK.

To turn it off, set `PIPEFALL_RESTORE` to `off` in a settings file's `env`:

```json
{
  "env": {
    "PIPEFALL_RESTORE": "off"
  }
}
```

In `~/.claude/settings.json`, it's off for you everywhere. In a project's
`.claude/settings.json`, it's off for everyone in that project
(`.claude/settings.local.json`: for you alone). In managed settings, it's off for
everyone in an organisation.

## Updating

Pipefall updates its own copy (binary, skill and settings entries), however it was
installed:

- **Daily, in the background.** At most once a day, at a session's start, it checks
  for a new release without making the session wait. A handover or a restore never
  touches the network.
- **Signed releases only.** A release must be signed with pipefall's release key
  (Ed25519; the binary carries the public half), and its binary must match the
  signed checksum.
- **On trial, with switching back.** A new version goes in beside the current one,
  is run once on your machine, and then takes over the hooks; events already under
  way finish on the old one. The old version watches the new one's first runs. If
  one fails, it points everything back at itself, and that version is never taken
  again. The new one has proven itself after 10 good runs over a day, or 1 over a
  week.
- **Claude Code's own update settings, and none of pipefall's:**
  - `autoUpdatesChannel`: `latest`, the default, takes the newest release; `stable`
    takes the newest that's at least a week old. A withdrawn release is never
    taken.
  - `DISABLE_AUTOUPDATER` or `DISABLE_UPDATES` in a settings file's `env`, at any
    scope, turns the daily check off. `pipefall update` still updates under
    `DISABLE_AUTOUPDATER`, and refuses under `DISABLE_UPDATES`, as `claude update`
    does.

There's no pin: to stay on one version, install it with `PIPEFALL_VERSION` and turn
updates off.

Where pipefall is a plugin, Claude Code updates the plugin's own files only when
you run `claude plugin update pipefall@pipefall`, or by itself if you turn on
auto-update for pipefall's marketplace. Checking costs a few bytes: the plugin is
downloaded again only when a release has replaced the `plugin` branch. The
plugin's first start never puts an older binary over a newer own copy.

## For organisations

**To allow pipefall's source,** add its marketplace, the repository at its
`plugin` branch, to the allowlist in your managed settings:

```json
{
  "strictKnownMarketplaces": [
    { "source": "github", "repo": "elijahmontenegro/pipefall", "ref": "plugin" }
  ]
}
```

Your people can then install the plugin themselves.

**To switch it on for everyone,** register its marketplace and turn the plugin on
in your managed settings:

```json
{
  "extraKnownMarketplaces": {
    "pipefall": {
      "source": { "source": "github", "repo": "elijahmontenegro/pipefall", "ref": "plugin" }
    }
  },
  "enabledPlugins": {
    "pipefall@pipefall": true
  }
}
```

Claude Code installs it at each person's next session start. A plugin you turn on
in managed settings keeps its hooks even under `allowManagedHooksOnly`, which
otherwise runs only the hooks you deploy. `false` there turns pipefall off for
everyone, both registrations.

**What still can't run it:**

- With `allowManagedHooksOnly`, hooks from people's own settings and from plugins
  they install themselves don't run: pipefall runs only where you switch it on as
  above.
- With `strictPluginOnlyCustomization` covering hooks, hooks from people's own
  settings don't run, but plugins' hooks do: pipefall runs as a plugin where its
  source is allowed.
- With `strictPluginOnlyCustomization` covering skills, the `/pipefall` skill
  doesn't load. At each session start, pipefall tells Claude in one line where the
  same text is.
- With `disableAllHooks`, no hook runs, a plugin's included, so pipefall can't run.

`pipefall status` says which of these hold on a machine.

**Updates:** pipefall follows your managed update settings for Claude Code. A
managed `autoUpdatesChannel`, and `DISABLE_AUTOUPDATER` or `DISABLE_UPDATES` in a
managed `env`, apply to pipefall's own copy too.

## What it reads and writes

- **It reads Claude Code's own records:** the session logs under
  `~/.claude/projects/`, agent definitions and their memory indexes, the plugin
  records under `~/.claude/plugins/`, and the settings files at every scope, managed
  ones included. Of settings, it reads only what says whether pipefall is on, what's
  locked, and how updates are set.
- **It writes only** in its own folder, its entries in `~/.claude/settings.json`
  and its skill folders, plus the PATH entry or link of a direct install, and the
  copy of `settings.json` that uninstalling leaves in `~/.claude/backups/`. The
  handover's and the restore's renderings go in its own folder; `pipefall
  transcript` writes where you tell it, `~/Documents` by default.
- **It never writes in a project.** A charge's definition and memory are the
  project's own.
- **Nothing leaves the machine** except the daily check for releases, and
  `pipefall update`: plain downloads from pipefall's GitHub releases, which send
  nothing about you or your sessions.

## Building from source

Pipefall is Go, standard library only, built with the Go release that `go.mod`'s
`toolchain` line names.

```
git clone https://github.com/elijahmontenegro/pipefall
cd pipefall
go run ./tools/build
```

That writes the binaries for macOS, Linux and Windows, on amd64 and arm64, into
`dist/`, with `SHA256SUMS`. `go run ./tools/build -targets host` builds this
machine's only. `dist/pipefall` is the launcher the plugin's hooks run: it starts
the binary for the machine.

To use the build:

- for one session, load the folder as a plugin: `claude --plugin-dir <folder>`;
- or add the folder as a marketplace, `claude plugin marketplace add <folder>`,
  and install the plugin as above;
- or install it directly: `dist/pipefall install` (`dist\pipefall.exe install` in
  PowerShell).

To run the checks:

```
gofmt -l .
go vet ./...
go test ./...
```

The tests run the hooks as Claude Code does, every part at once, on made-up
projects and logs, in scratch folders only: with pipefall's own renderer, or a
stand-in where a test needs a document of a known size, a slow render or a
failing one. A few use `sh`, `perl` or `git` where the machine has them, and skip
where it doesn't. They read the order the parts went in from the parts' own
notes, which pipefall writes only while `PIPEFALL_TEST_ORDERLOG` is set: on a
busy machine a test learns of the parts' ends out of order, and a wall clock can
step back.

Where things are:

| Where | What |
| --- | --- |
| `cmd/pipefall/` | The command, and the tests that run it whole |
| `internal/` | Its packages: the renderer (`render`, `transcript`, `logs`, `clean`, `paste`), the hooks (`handover`, `restore`, `parts`, `charge`, `check`), installing and updating (`register`, `settings`, `update`, `own`) |
| `.claude-plugin/`, `hooks/hooks.json`, `dist/pipefall` | The plugin: its manifest, its hooks, and the launcher they run |
| `skill/`, `templates/`, `docs/` | The skills pipefall installs, and what they carry |
| `install.sh`, `install.ps1` | The one-line installers |
| `.github/workflows/` | The tests on every push, and the release on every tag |
| `tools/` | `build`, `hooksjson`, `releases` (the signed release index, and a release made from a build) and `compare` |

`hooks/hooks.json` is generated from the binary's constants by
`go run ./tools/hooksjson`; a test fails until the committed file matches.

The skills pipefall installs are `skill/SKILL.md` (with `templates/charge.md` and
`docs/case-study.md`) and `skill/transcript/SKILL.md` (with `docs/transcript.md`),
carried in the binary. They aren't under `skills/`, where Claude Code would load
them as the plugin's own: pipefall installs them itself, so they work where the
plugin can't load, and the transcript skill only where its name is free.

### Checking a change to the renderer

`tools/compare` compares two builds on your own sessions:

```
go run ./tools/compare render -a HEAD -pick 6 -agents 4
go run ./tools/compare render -a HEAD -all -j 4 -- --verbose
go run ./tools/compare restore -a HEAD -pick 3
```

`-a` names the build to compare against: a pipefall binary, or any revision of the
repository, which it builds. `-b` names the other, the working tree unless given.
`render` runs `pipefall transcript` on each log with both, the flags after `--`
included, and compares the documents, the whole records beside them, their names
and the notes. `restore` does the same for what pipefall puts back after a
compaction, then starts the parts as Claude Code does and checks that they insert
the document whole and in order. Each difference is reported by kind (a block
missing, extra, moved or reworded, spacing, an elision, the document's structure)
and by position, never by what a log says, so a run can be shared. With no log
named, `-pick`, `-agents` and `-exports` choose logs of every size, and `-all`
takes every one.

### Releasing

A release is a tag, `v` and the version in `.claude-plugin/plugin.json`, on a
clean commit. The release workflow builds the six binaries on Linux, macOS and
Windows, and goes on only if all three built the same bytes. It then:

- adds the release to the index, `RELEASES`, and signs it with the release key;
- replaces the `plugin` branch with one commit: the plugin with its binaries, the
  launcher and the macOS and Linux binaries recorded as programs. It keeps no
  older build: the plugin's binaries only start pipefall's own copy, which
  updates itself from the releases;
- publishes the GitHub release, with the binaries, `SHA256SUMS`, `RELEASES` and
  its signature, the installers and `LICENSE`, as the updater and the one-line
  installs expect.

The only setup on GitHub is an environment named `release`, its deployments
limited to `v*` tags, holding one secret, `PIPEFALL_RELEASE_KEY`, the private
release key. Only the job that publishes runs in that environment, so no other
job, branch or workflow can read the key. The workflow pushes the branch with
its own token. Without the secret, the release stops before it changes anything,
and says so. `go run ./tools/releases make` and `push` are the workflow's steps,
and their tests make two releases into a scratch repository.

## Why it is shaped this way

`docs/case-study.md`: the two charges that built a web application, what carried
forward from one agent to the next, and the incident behind each rule of the
practice.

## Licence

MIT: see `LICENSE`.
