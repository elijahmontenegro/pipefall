# A case study: two charges building a web application

Read this when you are about to run a charge and want to know why the practice in
the pipefall skill (`SKILL.md`) is shaped as it is. Every rule there came from
something that happened here.

## The setting

A web application was built from 29 October to 19 November 2026 by one main
session and two charges: a server builder and a front-end engineer. About 125
agents carried them, 74 on the server and 53 on the front end. Each charge worked
in its own git worktree, one step per branch, and the main session merged each
step, recorded what it decided, and used the result as a person before the next.
Auto-compaction was off: an agent ran until its context filled, then the next one
started with its predecessors' last three sessions in its context. A typical
handover was 1,200 to 1,700 lines in 16 to 24 parts, of the 40 that fit.

## What carried forward

**Methods, not only facts.** A survey of which database reads a guard held was
made with a throwaway Python script that was never committed. Its successor knew
of it only through the handover. It rebuilt the method in Go as a lasting test, and
checked that it found the same 270 of 414 statements as the script had. Memory
alone would have held a sentence about the result, not how it was got.

**Corrections, once.** Rules learned the hard way stayed learned across about
twenty agents without being said again: set `pipefail` before cutting a check's
output with `tail`; after a fix, rerun only the failed files; wait for your own
runs rather than ending your turn.

**The main session's messages.** A step changed while an agent worked on it (the
user widened a brief, or the main session said the branch underneath had moved)
reached the next agent through the handover. This holds only because the renderer
prints a message sent mid-turn; before it did, one handover lacked a widened
brief, and the main session stopped and asked before starting the next agent.

**Its voice.** Reports kept one shape across agents (whether everything passed and
what ran, the commit, what was done and not, choices left open, what was
measured), so the main session read every step the same way.

**What does not carry well.** Blind spots inherit as faithfully as knowledge. An
agent accepted a layout that drew a long screenshot as a strip 111 pixels wide
because an earlier decision allowed it; the main session found it only by using the
result. A charge still needs someone looking at what it makes.

## The rules, and what each came from

- **Say findings in words.** The transcript keeps an agent's words and its failed
  calls, not what its tools printed. A finding never put into a sentence is gone
  at the stop.
- **Commit work in progress, saying done, left and failing.** A machine restart
  zeroed a branch's ref and a worktree's index while an agent committed; the
  commit itself was whole, and nothing was lost because the work was committed.
- **Never fork, never start an agent.** An agent near its limit forked itself
  twice; a fork carries the whole context, and both died on their first turn with
  nothing done.
- **A large step goes to a new agent once the running one is past about 300K.** A
  step that took about 600K was given to an agent already at 404K, and it died
  mid-step. A small step still resumes the running agent, which keeps its raw
  context.
- **Wait for your own runs in the foreground.** An agent that ends its turn while
  its tests run is handed back before their result, and the result reaches no one.
- **Check every start.** Two faults were found only by checking: a race between
  parts that once dropped part 2 (now each part waits for the one before it to
  end), and a restart that left an agent's metadata as null bytes, so an older agent
  was handed over in its place (now the type is also read from the agent's log).
- **After a stop, let a running test batch finish before starting the next agent,**
  and start it with "Carry on." and what happened since the last words, so its
  first act is not to rerun what was already running.
- **Never call an agent "fresh".** Every agent of a charge inherits: a resumed one
  its raw context, a new one its predecessors' handover and the charge's memory.
- **Never frame the transcript as a cost.** What it holds is the point. The only
  limit is mechanical: whether it fits the hook's parts.

## How the main session ran it

It sent its building steps to the charges and made every other change itself: it
recorded decisions, resolved merge conflicts, fixed its own tools and made small
changes directly. That was this project's division of the work, not a rule of
pipefall's.

For each step it wrote a brief naming the branch, the decisions the step builds,
what to read first, and the checks to run; checked the handover before starting a
new agent and the start after; resumed a running agent with the next step when it
was small; told a running agent when the ground moved under it; merged each step,
recorded its choices, and tried the result before the next. When something about a
handover was in doubt, it stopped and asked rather than start an agent on it.

## A second project: what to send a charge

In another project, a session read its project's line "Building goes to them" (to
the charges) as "I make no changes". It sent two one-line edits to a list to the
project's platform charge, which another session was driving. Each errand became the
charge's most recent history: the next agent the other session started continued
from the errand instead of from its own last step, and that session's brief had to
set it straight.

Two things follow, and both are now in the skill. A charge is the project's: any
session sends it the work it is charged with. And what an agent of a charge does
becomes what its next agent continues from, so a charge gets only its own work;
whoever is at hand does the rest.
