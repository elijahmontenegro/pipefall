package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/register"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/settings"
	"github.com/elijahmontenegro/pipefall/internal/update"
	"github.com/elijahmontenegro/pipefall/internal/userpath"
)

// roles says how each version of a release this test binary stands in for
// behaves, and the release key it was built with.
type roles struct {
	Key      string            `json:"key"`
	Plugin   string            `json:"plugin"`   // the version of a copy outside bin/
	Versions map[string]string `json:"versions"` // good, panics, crashes, lies, or panics at messages
}

// TestMain lets this test binary be pipefall itself: with
// PIPEFALL_TEST_RELEASES naming a roles file, it runs as the release of the
// version whose bin/<version>/ folder it is in, as that version's role says.
// With PIPEFALL_TEST_AS=pipefall, it runs as pipefall as it is built, and with
// PIPEFALL_TEST_AS=faulty as one that fails where nothing can recover from it.
func TestMain(m *testing.M) {
	fixture.StandBy()
	if path := os.Getenv("PIPEFALL_TEST_RELEASES"); path != "" {
		os.Exit(asRelease(path))
	}
	switch os.Getenv("PIPEFALL_TEST_AS") {
	case "faulty":
		time.AfterFunc(200*time.Millisecond, func() { panic("made to fail") })
		main()
	case "pipefall":
		main()
	}
	os.Exit(m.Run())
}

func asRelease(path string) int {
	var r roles
	data, _ := os.ReadFile(path)
	if json.Unmarshal(data, &r) != nil {
		return 99
	}
	exe, _ := os.Executable()
	version := r.Plugin
	if filepath.Base(filepath.Dir(filepath.Dir(exe))) == "bin" {
		version = filepath.Base(filepath.Dir(exe))
	}
	release.Version, update.PublicKey = version, r.Key
	register.UserPath, userpath.Broadcast = nil, func() {} // never the real Path
	role := r.Versions[version]
	if role == "lies" {
		release.Version = "9.9.9"
	}
	var stdin io.Reader = os.Stdin
	carries := os.Args[1] == "handover" || os.Args[1] == "restore"
	if carries && (role == "panics" || role == "crashes") || os.Args[1] == "tell" && role == "panics at messages" {
		event, _ := io.ReadAll(os.Stdin)
		if !bytes.Contains(event, []byte("pipefall-trial")) { // the trial run passes; real events fail
			stdin = failing{role}
		} else {
			stdin = bytes.NewReader(event)
		}
	}
	return run(os.Args[1:], stdin, os.Stdout, os.Stderr)
}

// failing is a stdin that panics, or ends the process at once, when read.
type failing struct{ how string }

func (f failing) Read([]byte) (int, error) {
	if f.how == "crashes" {
		os.Exit(3)
	}
	panic("a release that fails on purpose")
}

// releases is a scratch Claude home, a release key, and a local server of
// signed releases, all of them this test binary.
type releases struct {
	t                *testing.T
	base, home, file string
	roles            roles
	priv             ed25519.PrivateKey
	binary           []byte
	files            map[string][]byte
	index            update.Index
	slow             time.Duration // how long the server takes over the index
	indexed          atomic.Int32  // how often the index was fetched
}

func newReleases(t *testing.T) *releases {
	pub, priv, _ := ed25519.GenerateKey(nil)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	r := &releases{t: t, base: base, home: filepath.Join(base, "claude"), priv: priv, binary: binary,
		file: release.File(runtime.GOOS, runtime.GOARCH), files: map[string][]byte{},
		roles: roles{Key: base64.StdEncoding.EncodeToString(pub), Plugin: "0.7.0", Versions: map[string]string{}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if data, ok := r.files[req.URL.Path]; ok {
			if strings.HasSuffix(req.URL.Path, "/RELEASES") {
				r.indexed.Add(1)
				time.Sleep(r.slow)
			}
			w.Write(data)
			return
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(srv.Close)
	for k, v := range map[string]string{
		"CLAUDE_CONFIG_DIR": r.home, "CLAUDE_PROJECT_DIR": filepath.Join(base, "project"), "PIPEFALL_STATE": "",
		"PIPEFALL_RELEASES": srv.URL, "PIPEFALL_TEST_RELEASES": filepath.Join(base, "roles.json"),
		"DISABLE_AUTOUPDATER": "1", // no detached check starts behind the test's back
		"DISABLE_UPDATES":     "", "CLAUDE_PLUGIN_DATA": filepath.Join(base, "data", "pipefall-pipefall"),
	} {
		t.Setenv(k, v)
	}
	os.MkdirAll(filepath.Join(base, "project"), 0o755)
	os.MkdirAll(filepath.Join(r.home, "plugins"), 0o755)
	os.WriteFile(filepath.Join(r.home, "plugins", "installed_plugins.json"),
		[]byte(`{"version": 2, "plugins": {"pipefall@pipefall": [{"scope": "user", "version": "0.7.0"}]}}`), 0o644)
	os.WriteFile(filepath.Join(r.home, "settings.json"), []byte("{\n  \"theme\": \"dark\"\n}\n"), 0o644)
	return r
}

// publish adds a release of a role, and signs the index anew.
func (r *releases) publish(version, role string) {
	sum := sha256.Sum256(r.binary)
	r.index.Sequence++
	r.index.Releases = append(r.index.Releases, update.Release{Version: version, Published: time.Now().Add(-30 * 24 * time.Hour),
		Files: map[string]string{r.file: hex.EncodeToString(sum[:])}})
	r.files["/download/v"+version+"/"+r.file] = r.binary
	data := r.index.Format()
	r.files["/latest/download/RELEASES"] = data
	r.files["/latest/download/RELEASES.sig"] = ed25519.Sign(r.priv, data)
	r.roles.Versions[version] = role
	roles, _ := json.Marshal(r.roles)
	os.WriteFile(os.Getenv("PIPEFALL_TEST_RELEASES"), roles, 0o644)
}

// pipefall runs a binary of pipefall with an event on stdin.
func (r *releases) pipefall(bin, event string, args ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Stdin = strings.NewReader(event)
	out, err := cmd.CombinedOutput()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}
	return string(out), code
}

const (
	sessionStart = `{"hook_event_name":"SessionStart","source":"startup","session_id":"s","cwd":""}`
	agentStart   = `{"hook_event_name":"SubagentStart","session_id":"s","agent_id":"a","agent_type":"Explore","cwd":"","transcript_path":""}`
	message      = `{"hook_event_name":"UserPromptSubmit","session_id":"s","cwd":"","transcript_path":"","prompt":"Go on."}`
)

// entries checks that pipefall's settings entries are events, and that the
// person's own setting is still there.
func (r *releases) entries(events hooks.Events, what string) {
	r.t.Helper()
	data, _ := os.ReadFile(own.Settings())
	if err := settings.Check(data, &events, own.Mine); err != nil {
		r.t.Errorf("%s: %v", what, err)
	}
	if !bytes.Contains(data, []byte(`"theme": "dark"`)) {
		r.t.Errorf("%s: the person's setting went", what)
	}
}

func (r *releases) record() own.Record {
	rec, _ := own.Read()
	return rec
}

// age makes the version on trial's trial a day and an hour old.
func (r *releases) age() {
	rec := r.record()
	then := time.Now().Add(-25 * time.Hour).UTC()
	rec.OnTrial = &then
	own.Write(rec)
}

// TestAnUpdateGoesInOnTrialAndBackWhenItFails runs the whole cycle, every
// version as a process of its own: the plugin installs 0.7.0; `pipefall
// update` puts 0.8.0 in on trial, watched by 0.7.0, whose upkeep hands over
// once 0.8.0 has proven itself; then 0.8.1, which panics in its first real
// run, and 0.8.2, which crashes in it, each go in on trial and are switched
// back by 0.8.0's upkeep, and are not taken again; 0.8.3, whose first run
// here fails, never goes in.
func TestAnUpdateGoesInOnTrialAndBackWhenItFails(t *testing.T) {
	r := newReleases(t)
	r.publish("0.7.0", "good")
	plugin := filepath.Join(r.base, "plugin", "dist", filepath.Base(own.Binary("x")))
	os.MkdirAll(filepath.Dir(plugin), 0o755)
	os.WriteFile(plugin, r.binary, 0o755)
	if out, code := r.pipefall(plugin, sessionStart, "upkeep"); code != 0 || out != "" {
		t.Fatalf("the plugin's first run: %d %q", code, out)
	}
	old, v080 := own.Binary("0.7.0"), own.Binary("0.8.0")
	r.entries(hooks.For(own.Command(old), nil), "after the plugin's first run")

	// 0.8.0 goes in on trial, its upkeep entry still running 0.7.0.
	r.publish("0.8.0", "good")
	if out, code := r.pipefall(old, "", "update"); code != 0 || !strings.Contains(out, "0.8.0 is installed, on trial") {
		t.Fatalf("pipefall update: %d %s", code, out)
	}
	if rec := r.record(); rec.Version != "0.8.0" || rec.Previous != "0.7.0" || rec.OnTrial == nil {
		t.Fatalf("the record after the update: %+v", rec)
	}
	r.entries(hooks.Watched(own.Command(v080), own.Command(old), nil), "0.8.0 on trial")

	// Its real runs end well; a day on, 0.7.0's upkeep hands over.
	for i := 0; i < 10; i++ {
		if out, code := r.pipefall(v080, agentStart, "handover", "--part", "1", "--parts", "40"); code != 0 || out != "" {
			t.Fatalf("a run of 0.8.0: %d %q", code, out)
		}
	}
	r.pipefall(old, sessionStart, "upkeep")
	if rec := r.record(); rec.OnTrial == nil {
		t.Fatal("within the day, 0.8.0 was taken as proven")
	}
	r.age()
	r.pipefall(old, sessionStart, "upkeep")
	if rec := r.record(); rec.OnTrial != nil || rec.Version != "0.8.0" || rec.Previous != "0.7.0" {
		t.Fatalf("after 0.8.0 proved itself: %+v", rec)
	}
	r.entries(hooks.For(own.Command(v080), nil), "0.8.0 proven")
	if _, err := os.Stat(old); err != nil {
		t.Error("the version before went as soon as the new one was proven")
	}

	// 0.8.1 panics in its first real run; 0.8.2 crashes in it.
	for _, c := range []struct{ version, role, why string }{{"0.8.1", "panics", "failed: panic"}, {"0.8.2", "crashes", "never ended"}} {
		r.publish(c.version, c.role)
		bin := own.Binary(c.version)
		if out, code := r.pipefall(v080, "", "update"); code != 0 || !strings.Contains(out, c.version+" is installed, on trial") {
			t.Fatalf("pipefall update to %s: %d %s", c.version, code, out)
		}
		r.entries(hooks.Watched(own.Command(bin), own.Command(v080), nil), c.version+" on trial")
		out, code := r.pipefall(bin, agentStart, "handover", "--part", "1", "--parts", "40")
		if c.role == "panics" && (code != 0 || out != "") {
			t.Errorf("%s panicking still exits 0 and prints nothing: %d %q", c.version, code, out)
		}
		if c.role == "crashes" {
			backdate(t, c.version) // the crashed run's note, as it stands a minute later
		}
		r.pipefall(v080, sessionStart, "upkeep")
		if rec := r.record(); rec.Version != "0.8.0" || rec.OnTrial != nil {
			t.Fatalf("after %s failed, 0.8.0's upkeep should have switched back: %+v", c.version, rec)
		}
		r.entries(hooks.For(own.Command(v080), nil), "switched back from "+c.version)
		if why := update.Bad()[c.version]; !strings.Contains(why, c.why) {
			t.Errorf("%s is noted bad as %q", c.version, why)
		}
		if _, err := os.Stat(bin); !os.IsNotExist(err) {
			t.Errorf("%s's binary is still there", c.version)
		}
		if out, _ := r.pipefall(v080, "", "update"); !strings.Contains(out, "0.8.0 is the newest") {
			t.Errorf("after %s was switched back, update took it again: %s", c.version, out)
		}
	}

	// 0.8.3 fails its run here before anything points at it.
	r.publish("0.8.3", "lies")
	if out, code := r.pipefall(v080, "", "update"); code != 1 || !strings.Contains(out, "failed its first run here") {
		t.Errorf("a release whose first run fails: %d %s", code, out)
	}
	r.entries(hooks.For(own.Command(v080), nil), "after 0.8.3's first run failed")

	// DISABLE_UPDATES turns off `pipefall update` as well.
	t.Setenv("DISABLE_UPDATES", "true")
	if out, code := r.pipefall(v080, "", "update"); code != 1 || !strings.Contains(out, "updates are off here (DISABLE_UPDATES in the environment)") {
		t.Errorf("with DISABLE_UPDATES: %d %s", code, out)
	}
	t.Setenv("DISABLE_UPDATES", "")
	out, _ := r.pipefall(v080, "", "status", filepath.Join(r.base, "project"))
	for _, want := range []string{"0.8.1 is not taken again", "0.8.2 is not taken again", "automatic updates off (DISABLE_AUTOUPDATER in the environment)"} {
		if !strings.Contains(out, want) {
			t.Errorf("status doesn't say %q:\n%s", want, out)
		}
	}
}

// TestMessagesProveNothing: a version on trial runs with every message, and has nothing to
// do then. However many there are, they don't prove it; but one that fails at one has it
// switched back, and Claude Code is told nothing of that, nor kept from the message.
func TestMessagesProveNothing(t *testing.T) {
	r := newReleases(t)
	r.publish("0.7.0", "good")
	plugin := filepath.Join(r.base, "plugin", "dist", filepath.Base(own.Binary("x")))
	os.MkdirAll(filepath.Dir(plugin), 0o755)
	os.WriteFile(plugin, r.binary, 0o755)
	r.pipefall(plugin, sessionStart, "upkeep")
	old := own.Binary("0.7.0")
	for _, c := range []struct{ version, role string }{{"0.8.0", "good"}, {"0.8.1", "panics at messages"}} {
		r.publish(c.version, c.role)
		if out, code := r.pipefall(old, "", "update"); code != 0 || !strings.Contains(out, c.version+" is installed, on trial") {
			t.Fatalf("pipefall update to %s: %d %s", c.version, code, out)
		}
		for range 12 {
			if out, code := r.pipefall(own.Binary(c.version), message, "tell"); code != 0 || out != "" {
				t.Fatalf("a message with %s: %d %q", c.version, code, out)
			}
		}
		r.age()
		r.pipefall(old, sessionStart, "upkeep")
		switch rec := r.record(); {
		case c.role == "good" && (rec.OnTrial == nil || rec.Version != c.version):
			t.Fatalf("twelve messages settled the trial of %s: %+v", c.version, rec)
		case c.role != "good" && (rec.OnTrial != nil || rec.Version != "0.7.0" || !strings.Contains(update.Bad()[c.version], "(tell) failed: panic")):
			t.Fatalf("after %s failed at a message: %+v, %v", c.version, rec, update.Bad())
		}
		if c.role == "good" { // back, as if it had never come
			if out, code := r.pipefall(old, "", "switch", "--back-from", c.version, "--why", "the test goes on"); code != 0 {
				t.Fatalf("back from %s: %d %s", c.version, code, out)
			}
		}
	}
}

// backdate makes a version's notes of runs under way a minute old.
func backdate(t *testing.T, version string) {
	notes, _ := filepath.Glob(filepath.Join(own.State(), "trial", version, "*.run"))
	if len(notes) == 0 {
		t.Fatalf("the crashed run of %s left no note", version)
	}
	for _, path := range notes {
		var n map[string]any
		data, _ := os.ReadFile(path)
		json.Unmarshal(data, &n)
		n["started"] = time.Now().Add(-time.Minute).UTC()
		data, _ = json.Marshal(n)
		os.WriteFile(path, data, 0o644)
	}
}

// TestTheDailyCheckDoesntHoldUpTheSession: with a check due and a slow
// server, the upkeep at a session's start returns at once, the check goes on
// detached and puts the update in, and the next session start that day
// checks nothing.
func TestTheDailyCheckDoesntHoldUpTheSession(t *testing.T) {
	r := newReleases(t)
	r.publish("0.7.0", "good")
	plugin := filepath.Join(r.base, "plugin", "dist", filepath.Base(own.Binary("x")))
	os.MkdirAll(filepath.Dir(plugin), 0o755)
	os.WriteFile(plugin, r.binary, 0o755)
	r.pipefall(plugin, sessionStart, "upkeep")
	old := own.Binary("0.7.0")
	r.pipefall(old, sessionStart, "upkeep") // its first run, which Windows scans, with nothing due
	r.publish("0.8.0", "good")
	r.slow = 2 * time.Second
	t.Setenv("DISABLE_AUTOUPDATER", "")

	began := time.Now()
	if out, code := r.pipefall(old, sessionStart, "upkeep"); code != 0 || out != "" {
		t.Fatalf("the upkeep: %d %q", code, out)
	}
	took := time.Since(began)
	if took > time.Second {
		t.Errorf("the upkeep took %s, waiting on the check", took)
	}
	t.Logf("the upkeep with a check due took %s", took.Round(time.Millisecond))
	for deadline := time.Now().Add(60 * time.Second); r.record().Version != "0.8.0"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			last, _ := update.ReadLast()
			t.Fatalf("the detached check didn't put 0.8.0 in: %+v", last)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if _, ok := update.ReadLast(); ok {
			break // the detached check has finished
		} else if time.Now().After(deadline) {
			t.Fatal("the detached check never finished")
		}
	}
	began = time.Now()
	r.pipefall(old, sessionStart, "upkeep")
	t.Logf("the next upkeep, with no check due, took %s", time.Since(began).Round(time.Millisecond))
	time.Sleep(500 * time.Millisecond)
	if n := r.indexed.Load(); n != 1 {
		t.Errorf("the index was fetched %d times in the day", n)
	}
	if last, _ := update.ReadLast(); last.Failed || !strings.Contains(last.Outcome, "0.8.0 is installed, on trial") {
		t.Errorf("the check's outcome: %+v", last)
	}
}
