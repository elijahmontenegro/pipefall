---
name: pipefall
description: Run a charge with pipefall - a long-running agent, one role (a builder, a front-end engineer) carried by one subagent after another, each new agent starting with its predecessors' transcript in its context. Use when setting up an agent whose work outlasts one agent's context, when starting, resuming or replacing an agent of a charge, after one stops (its context full, a restart, a usage limit), or when checking that one started with its handover.
---

# Pipefall: running a charge

A **charge** is a long-running agent: one role, carried by one subagent after
another, such as a builder taking steps one after another, a front-end engineer
or a reviewer. Each new agent starts where the last stopped, with its
predecessors' words, habits and memory. When an agent of the charge stops, the
next one starts with its *handover*: its predecessors' last sessions, rendered as
a transcript and put into its context before its first word by pipefall's
SubagentStart hook.
What they tried, found, decided and left carries forward in their own words, so
the learning that happened in context is not lost, and their outputs become the
next one's inputs. What they distilled lasts in the charge's memory, which Claude
Code keeps by itself.

A charge is the project's, not a session's. Any session sends it the work of its
role, and each new agent of it continues from the charge's last agent,
whichever session ran that one. Send a charge only its own work: what its agent
does becomes the history its next agent continues from, for every session. Everything
else, whoever is at hand does; a charge isn't a gate.

The hook acts only for an agent whose definition says `pipefall: true`, and only
when it starts new (a message to a live agent resumes it, whole, with nothing
added). It renders with pipefall's own renderer, in its own process: the same
one `"${PIPEFALL}" transcript` runs, so a handover reads as that command's
transcript does.

Why the practice below is shaped as it is, from the two charges that built a web
application (what carried forward, and the incident behind each rule):
`docs/case-study.md`, in this skill's folder. Read it before running a charge for
the first time.

## Making a charge

Make a charge for work that outlasts one context window, and give each charge one
role (a builder, a front-end engineer, a reviewer): never one charge for
everything. A handover carries habits as well as facts, and they are strongest
when every session in it is the same kind of work; a charge that does everything
hands on habits that pull different ways. A short task that fits in one context
window is an ordinary subagent's.

1. Write the subagent's definition from the template at
   `templates/charge.md` in this skill's folder into the project's
   `.claude/agents/<name>.md` (or `~/.claude/agents/` for every project). Keep
   `pipefall: true` and `memory:`; fill in what the project asks of it: where it
   works, how it tests, how it commits. Then say in a line of the project's own
   instructions what the charge is for, and that any session sends it the work
   of its role and does everything else itself.
2. An agent of a charge runs until its context fills and stops; pipefall takes
   the place of compaction. The template tells it why it must say its findings in
   words: the transcript keeps its words and its failed calls, not what its tools
   printed.
3. Every handover is the predecessors' last 3 sessions, for every charge; there
   is nothing to set. Those sessions are kept word for word; only if they run past
   what the 40 parts carry are their oldest turns left out, marked. The handover is
   all of the transcript: the transcript itself, in parts that Claude Code joins
   back into one, under its own heading line ("SubagentStart hook additional
   context:"). Pipefall adds nothing.
4. Claude Code takes up a new or changed subagent definition within the session.
   Pipefall's hook runs only for the charges it names, and names a new one at the
   next session's start, or when `"${PIPEFALL}" next <charge>` runs. So run `next`
   after making a charge, and before each new agent of it, as below. Its first
   agent has nothing to receive either way.

## Working with one

The commands below run pipefall's installed program. They are written for Bash; in
PowerShell, start each with `& `.

- **Before starting a new agent of a charge,** see what it will be given:
  `"${PIPEFALL}" next <charge>`
  It names the previous agent, the sessions, how many parts its transcript takes
  (at most 40) and the last lines. A wrong or missing
  handover is seen here, before an agent starts on it. It also brings the hook's
  list of charges up to date, and says so if it didn't name this one.
- **After starting one,** check its start with the agent's id from the result:
  `"${PIPEFALL}" check <agent id>`
  (With no id, it checks the newest agent of a charge to start in the project.)
  Every line should hold: the parts in order, joined equal to a transcript; the
  model's text after Claude Code's heading equal to the
  transcript, as the request Claude Code recorded shows it; the model meant; no
  hook errors; every line of its memory's index given. `--show` says only the
  heading and that comparison. If one does not, say so and stop that agent before it works on a
  handover in doubt. A part that did not go in (its process crashed or was
  killed) is named here as missing, and the rest still go in, in order; the
  next session's start tells the person too. Nothing in the agent's context
  says so.
- **If an agent of a charge seems to have started without its handover,**
  `"${PIPEFALL}" status` says whether pipefall does the work in this project, and
  if not, why: turned off, locked by the organisation, or not installed. It also
  says which charges the hook names.
- **The next step goes to the running agent** by message, whatever its size: it
  keeps its whole context. Don't start a new agent early to make room. If the
  running one fills its context partway through a step, it stops there, and the
  next agent carries on from that point.
- **When one stops** (its context full, a restart, a usage limit): look at what it
  left (its work-in-progress commits, what is uncommitted, anything of its still
  running). Let a running test batch finish, so its result is in the record. Then
  start a new agent with "Carry on." and a line on whatever happened after its
  last words. If a usage limit stopped it and it is still alive, a message resumes
  it instead, with no handover needed.
- **"Carry on." continues the step the transcript ends on,** which may be another
  session's. A new agent started for anything else gets a first message that says
  what its step is.
- **Don't start an agent of a charge while another agent of it is mid-step:** the
  new one would be handed that unfinished step as its own. `"${PIPEFALL}" next`
  shows which agent it would hand over.
- **A message sent mid-step** reaches the next agent through the handover; after
  sending one, check (with `"${PIPEFALL}" next`) that the handover holds it.
- **Tell a running agent when the ground moves under it** (a branch it builds on
  moved, a file it uses changed), with what it will meet.
- **An agent of a charge never forks or starts agents:** a fork carries its whole
  context and dies at once near the limit, and a helper works outside the handover
  the next agent receives.
- **Never call one "fresh".** Every agent of a charge inherits: say "a new agent,
  with its predecessors' handover".

## Where things are

- Handovers as rendered, part markers and `errors.log`: pipefall's state
  folder, `${PIPEFALL_STATE}`, one folder per project.
- To stop pipefall for one project: `claude plugin disable pipefall@pipefall --scope local`,
  or, where the plugin isn't installed, `"enabledPlugins": { "pipefall@pipefall": false }`
  in the project's `.claude/settings.local.json`. To remove it:
  `claude plugin uninstall pipefall@pipefall`, and `"${PIPEFALL}" uninstall` where
  it was installed directly. Nothing of it is in any project; the charges'
  definitions and memory are the project's own.
