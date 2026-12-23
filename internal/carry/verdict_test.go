package carry

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// What holds when an agent starts and when a session has compacted: one part's
// failure costs its own piece, and all the parts do one thing.

// moment is an event of either kind in a made-up project: an agent of a charge
// starting, whose charge has an agent that ended, or a session that has compacted.
type moment struct {
	p     *fixture.Project
	name  string // the conversation's
	hook  string // the command's first word
	event []byte // the event of the hook whose parts put the transcript in
	kind  string // that event's name
	log   string // the log the transcript is of
}

// eachMoment runs a test for both kinds, each in a project whose stand-in
// transcript has lines lines.
func eachMoment(t *testing.T, lines int, test func(t *testing.T, m moment)) {
	t.Run("an agent starts", func(t *testing.T) {
		p := fixture.New(t, lines)
		p.Define("builder", "", "")
		test(t, moment{p, "new", "handover", agentStart(p, "new", "builder"), "SubagentStart", p.Agent("old", "builder", true, nil, 0)})
	})
	t.Run("a session has compacted", func(t *testing.T) {
		p := fixture.New(t, lines)
		log := sessionLog(t, p, "cli")
		test(t, moment{p, sessionID, "restore", sessionStart(log, "compact"), "SessionStart", log})
	})
}

// run runs the parts listed of the event's count entries, all at once, and gives
// what each said.
func (m moment) run(t *testing.T, count int, list []int, env ...string) map[int]string {
	t.Helper()
	return said(t, launch(t, m.p, m.hook, m.event, count, list, env...), m.kind)
}

// split is run where the parts listed have env and the others don't: those begin the
// event, and the parts listed start once its render has begun. then runs once the
// parts listed have ended, while the others may still wait.
func (m moment) split(t *testing.T, count int, list []int, then func(), env ...string) map[int]string {
	t.Helper()
	var others func() map[int]string
	begun(t, m.p, m.name, func() {
		others = aside(func() map[int]string { return m.run(t, count, without(upTo(count), list...)) })
	})
	texts := m.run(t, count, list, env...)
	then()
	maps.Copy(texts, others())
	return texts
}

// TestADeadPartCostsItsOwnPiece: a part that never starts, the first, one in the
// middle or the last, costs its own piece and nothing else, and holds the rest up
// for parts.Wait at most. Starting late, it says nothing where a part has gone in
// after it; the last still has its place. In a restore every part after a dead one
// was once lost.
//
// Only the part after the dead one waits less than Wait, and it starts once the one
// before is in place: with a short wait for every part, a slow machine's start-up
// would shut out parts that are only late.
func TestADeadPartCostsItsOwnPiece(t *testing.T) {
	eachMoment(t, 500, func(t *testing.T, m moment) {
		const entries = 8
		total := len(m.run(t, entries, upTo(entries)))
		if total < 5 || total >= entries {
			t.Fatalf("the document should need five to %d parts, it needs %d", entries-1, total)
		}
		for _, which := range []string{"first", "middle", "last"} {
			t.Run("the "+which, func(t *testing.T) {
				if m.kind == "SubagentStart" {
					m.name = which
					m.event = agentStart(m.p, m.name, "builder")
				} else {
					prepare(t, m.p, m.log) // another compaction
				}
				dead := map[string]int{"first": 1, "middle": total / 2, "last": total}[which]
				after := dead + 1
				began := time.Now()
				others := aside(func() map[int]string { return m.run(t, entries, without(upTo(entries), dead, after)) })
				if dead > 1 {
					await(t, "the part before the dead one takes its place", func() bool {
						return len(leftBehind(t, m.p, fmt.Sprintf("%s-*.part%d.pid", m.name, dead-1))) > 0
					})
				}
				texts := m.run(t, entries, []int{after}, "PIPEFALL_TEST_WAIT=2s")
				maps.Copy(texts, others())
				took := time.Since(began)
				want := without(upTo(total), dead)
				if got := keys(texts); !slices.Equal(got, want) {
					t.Fatalf("with part %d dead, parts %v went in, want %v; errors.log:\n%s", dead, got, want, errorsLogged(m.p))
				}
				document := string(must(os.ReadFile(renderedOf(t, m.p, m.name).Transcript)))
				exactly(t, document, texts, want)
				if !inOrder(t, m.p, m.name, want) {
					t.Error("the parts that went in did not go in in order")
				}
				if missingLogged(m.p, m.name, dead) != (which != "last") {
					t.Errorf("errors.log, with part %d dead:\n%s", dead, errorsLogged(m.p))
				}
				if took > time.Minute {
					t.Errorf("the dead part held the others up: %s in all, with a wait of 2 s", took)
				}
				late := m.run(t, entries, []int{dead})
				if which == "last" {
					if late[dead] != parts.Cut(document)[dead-1] {
						t.Errorf("the last part, starting late, said %q", late[dead])
					}
				} else if len(late) > 0 {
					t.Errorf("part %d, shut out, went in late", dead)
				}
			})
		}
	})
}

// TestAPartKilledAsItWaitsCostsNoWait: a part that had taken its place and was
// killed before its piece is passed over as soon as its process is gone, and the
// part after it follows the one before it: it never overtakes a part the dead one
// was still waiting for.
func TestAPartKilledAsItWaitsCostsNoWait(t *testing.T) {
	eachMoment(t, 500, func(t *testing.T, m moment) {
		const entries, killed = 8, 3
		release := m.p.Hold()
		m.p.Set("PIPEFALL_TEST_WAIT", "4m")
		victim := command(t, m.p, m.event, nil, m.hook, "--part", strconv.Itoa(killed), "--parts", strconv.Itoa(entries))
		if err := victim.Start(); err != nil {
			t.Fatal(err)
		}
		others := aside(func() map[int]string { return m.run(t, entries, without(upTo(entries), killed)) })
		await(t, "the part takes its place", func() bool {
			return len(leftBehind(t, m.p, m.name+"-*.part"+strconv.Itoa(killed)+".pid")) > 0
		})
		victim.Process.Kill()
		victim.Wait()
		began := time.Now()
		release()
		texts := others()
		document := string(must(os.ReadFile(renderedOf(t, m.p, m.name).Transcript)))
		want := without(upTo(len(parts.Cut(document))), killed)
		if got := keys(texts); len(want) < 4 || !slices.Equal(got, want) {
			t.Fatalf("parts %v went in, want %v; errors.log:\n%s", got, want, errorsLogged(m.p))
		}
		exactly(t, document, texts, want)
		if !inOrder(t, m.p, m.name, want) || !missingLogged(m.p, m.name, killed) {
			t.Errorf("the order, or errors.log:\n%s", errorsLogged(m.p))
		}
		if took := time.Since(began); took > time.Minute {
			t.Errorf("the killed part held the others up: %s", took)
		}
	})
}

// TestAllThePartsDoOneThing: when the transcript is ready just as the deadline
// passes, or some parts have waited longer than others, one part's word is
// everyone's: either every part puts its piece in, or the first says that it is
// late and no other says anything. Each part once found out for itself, and one
// could give up while another found the transcript a moment later.
func TestAllThePartsDoOneThing(t *testing.T) {
	eachMoment(t, 500, func(t *testing.T, m moment) {
		round := 0
		// another makes the next event, of another transcript.
		another := func() {
			round++
			if m.kind == "SubagentStart" {
				m.name = fmt.Sprintf("new%d", round)
				m.event = agentStart(m.p, m.name, "builder")
				m.p.Agent("old", "builder", true, nil, 0, map[string]any{"type": "user", "rounds": strings.Repeat("x", round)})
			} else {
				wentOn(t, m.log)
			}
		}
		// ruled is the event's verdict, which its parts did.
		ruled := func(texts map[int]string) string {
			m.p.Settle()
			v := verdictOf(t, m.p, m.name)
			switch v.Is {
			case Late:
				if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.HasPrefix(texts[1], parts.Late) {
					t.Errorf("round %d: late, and parts %v said %q", round, got, texts[1])
				}
			case Ready:
				document := string(must(os.ReadFile(v.Transcript)))
				if got := keys(texts); !slices.Equal(got, upTo(len(parts.Cut(document)))) {
					t.Errorf("round %d: ready, and parts %v went in", round, got)
				}
				exactly(t, document, texts, keys(texts))
			default:
				t.Errorf("round %d: the verdict: %+v; errors.log:\n%s", round, v, errorsLogged(m.p))
			}
			return v.Is
		}
		// One part gives up long before the others would, and the transcript is there a
		// moment after.
		another()
		release := m.p.Hold()
		if is := ruled(m.split(t, 8, []int{3}, release, "PIPEFALL_TEST_DEADLINE=1s")); is != Late {
			t.Errorf("one part's deadline passed first, and the verdict is %s", is)
		}
		// All but the last give up about when the render ends.
		var were []string
		for _, render := range []string{"1800ms", "2s", "2200ms", "2400ms"} {
			another()
			m.p.Set("PIPEFALL_TEST_SLEEP", render)
			were = append(were, ruled(m.split(t, 8, upTo(7), func() {}, "PIPEFALL_TEST_DEADLINE=2s")))
		}
		t.Logf("the deadline about when the render ends: %v", were)
	})
}

// TestAPartGoesByTheEventItRecorded: a machine can be so slow that the deadline
// passes as a part records the event. The render it began goes on, so the part says
// that the transcript is late, as the verdict has it, and not that there is none.
func TestAPartGoesByTheEventItRecorded(t *testing.T) {
	p := fixture.New(t, 10)
	release := p.Hold()
	p.Setenv()
	t.Setenv("PIPEFALL_TEST_ROLE", "hook") // for the run that renders
	log := sessionLog(t, p, "cli")
	r := placed(p, sessionID)
	r.Conversation, r.hook, r.parts, r.part = Conversation{Name: sessionID, Log: log, Folder: p.Folder}, "SessionStart", parts.Count, 1
	if err := os.MkdirAll(p.Place(), 0o755); err != nil {
		t.Fatal(err)
	}
	mine := self
	t.Cleanup(func() { self = mine })
	self = func() (string, []string, error) {
		r.started = r.started.Add(-parts.Deadline)
		return mine()
	}
	if err := r.event(); err != nil || r.ev.ID != recordOf(t, p, sessionID).ID {
		t.Fatalf("the part is of the event %q: %v", r.ev.ID, err)
	}
	if v, err := r.verdict(); err != nil || v.Is != Late {
		t.Errorf("the verdict: %+v, %v", v, err)
	}
	release()
	await(t, "the render ends", func() bool { return fileExists(r.rendered(r.ev)) })
	if done := renderedOf(t, p, sessionID); done.Failed != "" || done.Parts == 0 {
		t.Errorf("how the render ended: %+v", done)
	}
}

// TestAStartWhoseTranscriptIsLateIsToldWhereItWillBe: an agent waits no longer than
// a session: past the deadline, its first part says in one line where the
// transcript will be, and the render goes on to put it there.
func TestAStartWhoseTranscriptIsLateIsToldWhereItWillBe(t *testing.T) {
	p := fixture.New(t, 500)
	p.Define("builder", "", "")
	log := p.Agent("old", "builder", true, nil, 0)
	m := moment{p, "new", "handover", agentStart(p, "new", "builder"), "SubagentStart", log}
	texts := m.split(t, 16, []int{1}, p.Hold(), "PIPEFALL_TEST_DEADLINE=1s")
	ev, v := recordOf(t, p, "new"), verdictOf(t, p, "new")
	if got := keys(texts); !slices.Equal(got, []int{1}) || v.Is != Late || texts[1] != v.Instead {
		t.Fatalf("the verdict %+v, and parts %v said %q", v, got, texts[1])
	}
	if ev.Transcript == "" || !strings.HasPrefix(texts[1], parts.Late+" ") || !strings.Contains(texts[1], " to "+ev.Transcript+": ") {
		t.Errorf("the first part said %q", texts[1])
	}
	p.Settle()
	if !fileExists(ev.Transcript) || len(leftBehind(t, p, "*_transcript_all.md")) != 1 {
		t.Errorf("the render did not go on to its end; errors.log:\n%s", errorsLogged(p))
	}
	if left := leftBehind(t, p, "*.pid", "*.lock", "*.making", "*.tmp"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestACompactionFasterThanItsNoticeIsOneEvent: Claude Code runs the PreCompact
// hook beside the compaction, so a compaction can be over before that hook has
// recorded anything. Its parts then record an event of their own; the notice, once
// it comes, leaves that one alone, or some parts would be of one transcript and
// some of another.
func TestACompactionFasterThanItsNoticeIsOneEvent(t *testing.T) {
	p := fixture.New(t, 500)
	log := sessionLog(t, p, "cli")
	release := p.Hold()
	var parted func() map[int]string
	first := begun(t, p, sessionID, func() {
		parted = aside(func() map[int]string { return restored(t, compact(t, p, log, 8)) })
	})
	prepare(t, p, log, "PIPEFALL_TEST_HELD=")
	release()
	texts := parted()
	if now := recordOf(t, p, sessionID); now.ID != first.ID || now.Maker == "" {
		t.Errorf("the notice recorded an event of its own, %+v, beside %+v", now, first)
	}
	document := document(t, p)
	if got := keys(texts); !slices.Equal(got, upTo(len(parts.Cut(document)))) {
		t.Errorf("parts %v went in; errors.log:\n%s", got, errorsLogged(p))
	}
	exactly(t, document, texts, keys(texts))
	if got := p.Renders(); len(got) != 1 {
		t.Errorf("renders: %v", got)
	}
}

// TestACompactionTriedAgainIsRestored: a compaction called off, before its parts
// ran or while they did, leaves an event behind, and nothing is said before the
// next one. That one gives notice of its own, so its parts put the session's work
// back all the same.
func TestACompactionTriedAgainIsRestored(t *testing.T) {
	p := fixture.New(t, 500)
	log := sessionLog(t, p, "cli")
	prepare(t, p, log) // called off before its parts
	first := recordOf(t, p, sessionID)
	prepare(t, p, log)
	if again := recordOf(t, p, sessionID); again.ID == first.ID {
		t.Error("the second compaction's notice recorded no event")
	}
	launch(t, p, "restore", sessionStart(log, "compact"), 8, []int{1, 2}) // called off during them
	prepare(t, p, log)
	texts := restored(t, compact(t, p, log, 8))
	document := document(t, p)
	if got := keys(texts); !slices.Equal(got, upTo(len(parts.Cut(document)))) {
		t.Errorf("parts %v went in; errors.log:\n%s", got, errorsLogged(p))
	}
	exactly(t, document, texts, keys(texts))
	// Nothing was said between them, so one transcript does for all three.
	if got := p.Renders(); len(got) != 1 {
		t.Errorf("renders: %v", got)
	}
}

// TestAnAgentIsGivenItsHandoverOnce: Claude Code can run an agent's start again
// before the agent has replied, as when its first request failed and it is sent a
// message. What it was given is in its context already.
func TestAnAgentIsGivenItsHandoverOnce(t *testing.T) {
	p := fixture.New(t, 500)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", 8)); len(texts) < 5 {
		t.Fatalf("parts %v went in", keys(texts))
	}
	if texts := inserted(t, start(t, p, "new", "builder", 8)); len(texts) > 0 {
		t.Errorf("parts %v went in again", keys(texts))
	}
	if logged := errorsLogged(p); logged != "" {
		t.Errorf("errors.log: %s", logged)
	}
}

// TestTheLineageIsFoundOnceForAStart: an agent of the charge can end while the
// parts of another's start wait; what goes in is the work found when the start
// began, one transcript, and the agent that ended goes to the next.
func TestTheLineageIsFoundOnceForAStart(t *testing.T) {
	p := fixture.New(t, 500)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, time.Hour)
	release := p.Hold()
	var parted func() map[int]string
	begun(t, p, "new", func() {
		parted = aside(func() map[int]string { return inserted(t, start(t, p, "new", "builder", 8)) })
	})
	p.Agent("meanwhile", "builder", true, nil, 0)
	release()
	texts := parted()
	ev := recordOf(t, p, "new")
	if len(ev.Lineage.Ended) != 1 || ev.Lineage.Ended[0].ID() != "agent-old" {
		t.Errorf("the lineage: %+v", ev.Lineage)
	}
	exactly(t, string(must(os.ReadFile(ev.Transcript))), texts, keys(texts))
	start(t, p, "newer", "builder", 8)
	if got, want := p.Renders(), []string{renderOf("agent-old.jsonl"), renderOf("agent-old.jsonl", "agent-meanwhile.jsonl")}; !slices.Equal(got,
		[]string{strings.Replace(want[0], "=40", "=8", 1), strings.Replace(want[1], "=40", "=8", 1)}) {
		t.Errorf("renders: %v", got)
	}
}

// TestARenderThatDiesIsBegunAgainOnce: the run that renders a session as it
// compacts can be stopped, with the hook it is or the machine; the parts then begin
// the render again, for the same event. One that dies again is the event's end,
// and the first part says so at once.
func TestARenderThatDiesIsBegunAgainOnce(t *testing.T) {
	p := fixture.New(t, 500)
	log := sessionLog(t, p, "cli")
	begin := func() Event {
		t.Helper()
		release := p.Hold()
		defer release()
		preparing := command(t, p, preCompact(log), nil, "restore", "prepare")
		ev := begun(t, p, sessionID, func() {
			if err := preparing.Start(); err != nil {
				t.Fatal(err)
			}
		})
		preparing.Process.Kill()
		preparing.Wait()
		return ev
	}
	ev := begin()
	texts := restored(t, compact(t, p, log, 8))
	document := document(t, p)
	if now := recordOf(t, p, sessionID); now.ID != ev.ID || !slices.Equal(keys(texts), upTo(len(parts.Cut(document)))) {
		t.Errorf("parts %v went in, of event %s, not %s; errors.log:\n%s", keys(texts), now.ID, ev.ID, errorsLogged(p))
	}
	exactly(t, document, texts, keys(texts))

	wentOn(t, log)
	ev = begin()
	began := time.Now()
	texts = restored(t, compact(t, p, log, 8, "PIPEFALL_TEST_ROLE=hook-crash"))
	if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.HasPrefix(texts[1], parts.Failed) || recordOf(t, p, sessionID).ID != ev.ID {
		t.Errorf("a render that died twice: parts %v said %q", got, texts[1])
	}
	if took := time.Since(began); took > time.Minute {
		t.Errorf("it took %s to say so", took)
	}
	if done := renderedOf(t, p, sessionID); !strings.Contains(done.Failed, "ended before it was done: exit status 3") {
		t.Errorf("how it ended: %+v", done)
	}
}

// TestMorePartsThanEntriesIsNoTranscript: a transcript rendered for more entries
// than the hook has, as an organisation's older ones could have, would lose its
// end without a word: none of it goes in, and the first part says so.
func TestMorePartsThanEntriesIsNoTranscript(t *testing.T) {
	p := fixture.New(t, 500)
	log := sessionLog(t, p, "cli")
	prepare(t, p, log)
	texts := restored(t, compact(t, p, log, 4))
	if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.HasPrefix(texts[1], parts.Failed) || !strings.Contains(texts[1], log) {
		t.Errorf("parts %v said %q", got, texts[1])
	}
	if logged := errorsLogged(p); !strings.Contains(logged, " parts, and the hook 4 entries") {
		t.Errorf("errors.log: %q", logged)
	}
}

// TestAProjectInADeepFolderIsServedToo: what pipefall keeps for it has paths longer
// than Windows gives a path unless asked. A start once failed there, the run that
// renders being started in that very folder.
func TestAProjectInADeepFolderIsServedToo(t *testing.T) {
	p := fixture.NewDeep(t, 500)
	if len(p.Place()) < 300 {
		t.Fatalf("the place is only %d characters long", len(p.Place()))
	}
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", 8))
	if len(texts) < 5 {
		t.Fatalf("parts %v went in; errors.log:\n%s", keys(texts), errorsLogged(p))
	}
	exactly(t, string(must(os.ReadFile(renderedOf(t, p, "new").Transcript))), texts, keys(texts))
	log := sessionLog(t, p, "cli")
	texts = restored(t, compact(t, p, log, 8))
	if len(texts) < 5 {
		t.Fatalf("parts %v went in; errors.log:\n%s", keys(texts), errorsLogged(p))
	}
	exactly(t, document(t, p), texts, keys(texts))
}

// TestAFirstAgentLeavesNothingToFollow: a charge's first agent goes on from
// nothing, and every part ends at once.
func TestAFirstAgentLeavesNothingToFollow(t *testing.T) {
	p := fixture.New(t, 500)
	p.Define("builder", "", "")
	if texts := inserted(t, start(t, p, "new", "builder", 8)); len(texts) > 0 {
		t.Errorf("parts %v went in", keys(texts))
	}
	if v := verdictOf(t, p, "new"); v.Is != Ready || v.Transcript != "" {
		t.Errorf("the verdict: %+v", v)
	}
	notes, _ := os.ReadDir(filepath.Join(p.Data, "unchecked"))
	if left := leftBehind(t, p, "*.pid", "*.lock", "*.md"); len(left) > 0 || len(notes) > 0 || errorsLogged(p) != "" {
		t.Errorf("left behind: %v, notes %d, errors.log %q", left, len(notes), errorsLogged(p))
	}
}
