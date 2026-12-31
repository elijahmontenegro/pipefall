---
name: pipefall
description: Run a charge with pipefall - a long-running agent, one role (a builder, a front-end engineer) carried by one subagent after another, each new agent starting with its predecessors' transcript in its context. Use when setting up an agent whose work outlasts one agent's context, when starting, resuming or replacing an agent of a charge, after one stops (its context full, a restart, a usage limit), or when checking that one started with its handover.
---

# Pipefall: running a charge

A **charge** is a long-running agent: one role, carried by one subagent after
another, such as a builder taking steps one after another, a front-end engineer
or a reviewer. Each new agent starts where the ones before it stopped, with their
words, habits and memory. It starts with its *handover*: the charge's latest
finished work, rendered as a transcript and put into its context before its first
word by pipefall's SubagentStart hook. When its context is compacted, it is given
that record again, with its own work after it.
What they tried, found, decided and left carries forward in their own words, so
the learning that happened in context is not lost, and their outputs become the
next one's inputs. What they distilled lasts in the charge's memory, which Claude
Code keeps by itself.

A charge is the project's, not a session's. Any session sends it the work of its
role, and each new agent of it continues from the charge's agents before it,
whichever sessions ran them. Send a charge only its own work: what its agents
do becomes the history its next agent continues from, for every session. Everything
else, whoever is at hand does; a charge isn't a gate.

The handover's hook acts only for an agent whose definition says `pipefall: true`,
and only when it starts new (a message to a live agent resumes it, whole, with
nothing added). The restore's hooks act after any compaction, in any session and any
subagent, a charge's or not. Both render with pipefall's own renderer, the same one
`"${PIPEFALL}" transcript` runs, so what they put in reads as that command's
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
2. When an agent's context fills, Claude Code compacts it to a summary, and
   pipefall puts the record back after that: the charge's work, then the agent's
   own. So it goes on from what was said, not from the summary alone. With
   auto-compact turned off, the agent stops there instead, and the next agent of
   the charge is handed that record. The template tells the agent why it must say
   its findings in words: the transcript keeps its words and its failed calls, not
   what its tools printed.
3. A handover is the charge's finished work, and there is nothing to set. What its
   agents finished since one of them last started or was compacted goes in whole,
   however long it is: the last agent's work when they run one after another,
   every one's when several ran side by side. So does a step with no report yet,
   back to its instructions, however many agents were cut off in it. Then comes the
   work before it, newest first, whole agents, up to about 2,000 lines. Every agent of
   the charge in the project counts, whichever session or workflow started it, in the
   order they ended. Of an agent still at work, the tasks it has finished go in. The one
   it is on does not, and the new agent is told at the end which that is, in the words
   that agent was told. An agent that compacted counts by its newest stretch, and
   what is older in it comes after, or as its summaries. The handover is all of
   the transcript: the transcript itself, in parts that Claude Code joins back
   into one, under its own heading line ("SubagentStart hook additional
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
  It names the agents whose work goes in, and any left out because they are still
  running; then how many parts the transcript takes (at most 40), its sessions,
  whose work was left out if it took more parts than that, and its last lines. A
  wrong or missing handover is seen here, before an agent starts on it. It also
  brings the hook's list of charges up to date, and says so if it didn't name this
  one.
- **After starting one,** check its start with the agent's id from the result:
  `"${PIPEFALL}" check <agent id>`
  (With no id, it checks the newest agent of a charge to start in the project. Of an
  agent that has been compacted, it says the same of its last restore. With a
  session's id, it checks that session's last restore.)
  It names the agents whose work went in. Every line after should hold: the parts
  in order, joined equal to a transcript; the model's text after Claude Code's
  heading equal to the transcript, as the request Claude Code recorded shows it;
  the model meant; no hook errors; every line of its memory's index given. `--show`
  says only the heading and that comparison. If one does not, say so and stop that
  agent before it works on a handover in doubt. A part that did not go in (its
  process crashed or was killed) is named here as missing, and the rest still go
  in, in order; the next session's start tells the person too, whichever session that
  is, and names the agent or the session it is about. Nothing in the
  agent's context says so.
- **If `check` says that one line went in in place of the transcript,** the agent
  started without its handover, and its own context says so. Either the transcript
  was not ready within 2 minutes, and that line says where it will be: have the
  agent read it there before it works. Or it could not be made, and the line says
  where the reason is.
- **If an agent of a charge seems to have started without its handover,**
  `"${PIPEFALL}" status` says whether pipefall does the work in this project, and
  if not, why: turned off, locked by the organisation, or not installed. It also
  says which charges the hook names.
- **A running agent takes a next step by message,** with its whole context. A new
  agent starts with the handover instead.
- **When one stops** (its context full, a restart, a usage limit): look at what it
  left (its work-in-progress commits, what is uncommitted, anything of its still
  running). Let a running test batch finish, so its result is in the record. Then
  start a new agent with "Carry on." and a line on whatever happened after its
  last words. If a usage limit stopped it and it is still alive, a message resumes
  it instead, with no handover needed.
- **"Carry on." continues the step the transcript ends on,** which may be another
  session's. A new agent started for anything else gets a first message that says
  what its step is.
- **An agent of a charge started while another is mid-step** is told so, whichever
  session started that one: which agent, for which session, what it was told, and to
  leave that step alone. So are you, as you start it. Read that before you go on: if the
  two steps are one, stop the new agent, or give it another. If they touch each other,
  message the session that is named, or the agent itself where this session started it. An
  agent told only to carry on, or to do the same step, does nothing, and says in its
  report that the other is at work. The one already at work is not told of the new one.
  `"${PIPEFALL}" next` names who is at work, and on what. Two that you start in the same
  message may not see each other yet: say in each one's first message what the other does.
- **If you are told that this session is running twice,** another process has the same
  session open, and an agent you believe stopped may be at work there. Do what the message
  says: tell the user, and settle which copy to keep. Until one is left, starting agents and
  workflows is refused, and so is messaging this session's own agents. Don't look for a way
  around that. It ends by itself, and you are told so with the first message after only one
  copy is left. From then on the warnings before it no longer hold.
- **A message sent mid-step** reaches the next agent through the handover, once the
  agent it was sent to has ended.
- **Tell a running agent when the ground moves under it** (a branch it builds on
  moved, a file it uses changed), with what it will meet.
- **An agent of a charge never forks or starts agents:** a fork carries its whole
  context and dies at once near the limit, and a helper works outside the handover
  the next agent receives.
- **Never call one "fresh".** Every agent of a charge inherits: say "a new agent,
  with its predecessors' handover".

## Where things are

- Handovers and restores as rendered, their whole records, and `errors.log`:
  pipefall's state folder, `${PIPEFALL_STATE}`, one folder per project. All but
  `errors.log` goes after 30 days.
- To stop pipefall for one project: `claude plugin disable pipefall@pipefall --scope local`,
  or, where the plugin isn't installed, `"enabledPlugins": { "pipefall@pipefall": false }`
  in the project's `.claude/settings.local.json`. To remove it:
  `claude plugin uninstall pipefall@pipefall`, and `"${PIPEFALL}" uninstall` where
  it was installed directly. Nothing of it is in any project; the charges'
  definitions and memory are the project's own.
