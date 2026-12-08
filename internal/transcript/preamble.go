package transcript

// preamble opens every document: what the record is, and how to read what
// the rendering does to it. The note on
// where the whole record is goes after its opening paragraph (withNote).
const preamble = "# Context for continuing this work\n" +
	"\n" +
	"This is the verbatim record of the sessions you are picking up. Treat it as your own prior\n" +
	"context: the decisions in it are decisions you made, the constraints the user set in it\n" +
	"still hold, and the work continues from where it stops.\n" +
	"\n" +
	"**It supersedes any compaction summary you were given.** You will usually also be holding\n" +
	"one \U00002014 \"This session is being continued from a previous conversation that ran out of\n" +
	"context\U00002026\" \U00002014 written automatically when the window filled. That summary is a lossy\n" +
	"compression of what is below. Where they differ, this is what happened; where the summary\n" +
	"names the current task or the next step, check it against the end of this record before\n" +
	"adopting it.\n" +
	"\n" +
	"What the rendering does to it, so you read it correctly:\n" +
	"\n" +
	"- **Tool calls appear only at the end, after the assistant's last words** \U00002014 work in flight\n" +
	"  that nothing below reports yet. Every earlier call, failed or not, is represented by what\n" +
	"  the assistant said about it; the header counts them all. At the start of a line, `\U000023BF` is\n" +
	"  a call made under the words above it; indented, `\U000023BF` is what a call returned. The last\n" +
	"  few calls show what they returned, the end of it where it is long; the others show\n" +
	"  output only when they failed. A subagent's report, a background task's completion and\n" +
	"  an image a call opened are results too, shown the same way \U00002014 never as a prompt.\n" +
	"- **`\U00002026` inside a tool call is content cut out of it** \U00002014 an embedded program, a bulk\n" +
	"  argument. The invocation around it says what ran; the payload is on disk.\n" +
	"  `[... elided]` in a message is the same for an attachment or a pasted transcript, and\n" +
	"  names how to fetch it: `transcript <id>` or `transcript <export>`.\n" +
	"- **`\U000023BF Session compacted and summarized\U00002026` is where context was lost at the time.** The work\n" +
	"  after that break was done without what precedes it, so earlier ground may be re-covered\n" +
	"  or contradicted there. That is history, not disagreement to resolve. `\U000023BF Context limit\n" +
	"  reached` above it means the break was forced rather than asked for.\n" +
	"- **`\U000023BF Interrupted by user`** ends a turn that did not finish. The plan stated above it was\n" +
	"  not carried out. Do not assume it was.\n" +
	"- **Reasoning is mostly not here.** Where a message said nothing but its thinking \U00002014 newer\n" +
	"  sessions keep their running commentary there \U00002014 the thinking is printed as its words.\n" +
	"  Thinking beside a message's own words is not printed, so there you get conclusions\n" +
	"  without the route. Where a decision matters and no reason is given, the reason is gone \U00002014\n" +
	"  re-derive it rather than assuming there was none.\n" +
	"- **Paths** are relative to the session's directory, absolute when outside it.\n" +
	"  `/home/claude` and `/mnt/user-data` are a cloud sandbox, not the local machine.\n" +
	"- **Sessions run oldest first**, each under its own header, and a later one did not\n" +
	"  necessarily inherit an earlier one's state.\n" +
	"- **`### N of M` sections, where present, are the only account of the stretch before them.**\n" +
	"  They are the compaction summaries the session wrote as it went, oldest first, standing in\n" +
	"  for the detail. Each was composed from the one before it plus the work since, and\n" +
	"  anything a later one repeats word for word is printed only there, so an older one can be\n" +
	"  short: it holds what the later ones stopped carrying. Read them as a sequence, not as one\n" +
	"  account. Treat it as established and lossy; the verbatim record starts again below them.\n" +
	"  The session's header says how many stand in.\n" +
	"\n" +
	"Before acting on anything here: files have been edited and branches have moved since. The\n" +
	"record says what was true when it was written. Read the current file before changing it."
