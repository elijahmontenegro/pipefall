// Package update keeps pipefall's own copy up to date, however it was
// installed, following Claude Code's own update settings (Policy).
//
// At most once a day, the session-start upkeep hands a check to a detached
// run of the own copy (Due, StartCheck, Auto), so no session waits on the
// network; a handover or a restore never touches it. `pipefall update` checks
// at once. A check fetches the signed index of releases (index.go), chooses
// one, and puts it in:
//  1. its binary must match the index's checksum, and the index carry the
//     release key's signature;
//  2. it goes beside the current one, in bin/<version>/;
//  3. it is run here once for each hook whose failure a person would notice: an
//     agent's start of no charge, a message, and a call that starts an agent. It
//     must say its version, and nothing else (TrialRun);
//  4. the new binary itself then points the settings entries at itself
//     (`pipefall switch --from <old>`), except the upkeep entry, which stays
//     with the version before, so that the old version watches the new one;
//     events under way finish on the binary that began them;
//  5. the old version's upkeep judges the new one from its runs (package
//     health): it hands over to it once proven, or points everything back at
//     itself if a run failed, and that version is not taken again.
package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/release"
)

// Base is where releases come from: pipefall's GitHub releases, or
// PIPEFALL_RELEASES, for tests and mirrors. Whatever it names, nothing goes
// in that the release key didn't sign.
func Base() string {
	if v := os.Getenv("PIPEFALL_RELEASES"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://github.com/elijahmontenegro/pipefall/releases"
}

// Daily is how often the automatic check runs, at most.
const Daily = 24 * time.Hour

func dir() string       { return filepath.Join(own.State(), "update") }
func stampPath() string { return filepath.Join(dir(), "checked") }
func lockPath() string  { return filepath.Join(dir(), "lock") }
func lastPath() string  { return filepath.Join(dir(), "last.json") }
func badPath() string   { return filepath.Join(dir(), "bad.json") }
func seenPath() string  { return filepath.Join(dir(), "seen.json") }
func watchLock() string { return filepath.Join(dir(), "watch.lock") }
func readJSON(p string, v any) bool {
	data, err := os.ReadFile(p)
	return err == nil && json.Unmarshal(data, v) == nil
}
func writeJSON(p string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	staging := fmt.Sprintf("%s.%d", p, os.Getpid())
	if err := os.WriteFile(staging, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(staging, p)
}

// Last is what the last check, or the last verdict on a version on trial,
// came to.
type Last struct {
	Time    time.Time `json:"time"`
	Outcome string    `json:"outcome"`
	Failed  bool      `json:"failed,omitempty"`
}

// WriteLast records an outcome.
func WriteLast(outcome string, failed bool) {
	writeJSON(lastPath(), Last{Time: time.Now().UTC(), Outcome: outcome, Failed: failed})
}

// ReadLast is the last outcome recorded.
func ReadLast() (Last, bool) {
	var l Last
	return l, readJSON(lastPath(), &l)
}

// Bad is the versions that failed here, and why: they are not taken again.
func Bad() map[string]string {
	bad := map[string]string{}
	readJSON(badPath(), &bad)
	return bad
}

// MarkBad notes a version that failed here.
func MarkBad(version, why string) {
	bad := Bad()
	bad[version] = why
	writeJSON(badPath(), bad)
}

// Run checks for a release newer than the own copy's, on the channel the
// update settings choose, and puts it in on trial. It says what it did, or
// why it did nothing.
func Run(project string) (string, error) {
	rec, ok := own.Read()
	if !ok {
		return "", errors.New("pipefall's own copy isn't installed: run `pipefall install` first")
	}
	if PublicKey == "" {
		return "", ErrNoKey
	}
	policy := ReadPolicy(project)
	ix, err := FetchIndex()
	if err != nil {
		return "", err
	}
	file := release.File(runtime.GOOS, runtime.GOARCH)
	bad := Bad()
	r := ix.Choose(policy.Channel, file, time.Now(), func(v string) bool { _, b := bad[v]; return b })
	if r == nil || !release.Newer(r.Version, rec.Version) {
		return fmt.Sprintf("pipefall %s is the newest on the %s channel", rec.Version, policy.Channel), nil
	}
	bin := own.Binary(r.Version)
	if err := fetchBinary(Base()+"/download/v"+r.Version+"/"+file, bin, r.Files[file]); err != nil {
		return "", fmt.Errorf("pipefall %s: %v", r.Version, err)
	}
	if err := TrialRun(bin, r.Version); err != nil {
		os.RemoveAll(filepath.Dir(bin))
		MarkBad(r.Version, "its first run here failed: "+err.Error())
		return "", fmt.Errorf("pipefall %s failed its first run here, and stays out: %v", r.Version, err)
	}
	from := rec.Version // the version that watches it: the last that proved itself
	if rec.OnTrial != nil && rec.Previous != "" {
		from = rec.Previous
	}
	if err := RunSwitch(bin, "--from", from); err != nil {
		why := "switching to it failed: " + err.Error()
		if back := RunSwitch(own.Binary(from), "--back-from", r.Version, "--why", why); back != nil {
			return "", fmt.Errorf("pipefall %s: %s; and switching back to %s failed: %v", r.Version, why, from, back)
		}
		return "", fmt.Errorf("pipefall %s: %s; %s stays", r.Version, why, from)
	}
	return fmt.Sprintf("pipefall %s is installed, on trial: %s stays until %s has proven itself", r.Version, from, r.Version), nil
}

// FetchIndex fetches the newest index and its signature, checks the
// signature, and refuses an index older than one already seen here.
func FetchIndex() (*Index, error) {
	data, err := get(Base()+"/latest/download/RELEASES", 1<<20)
	if err != nil {
		return nil, err
	}
	sig, err := get(Base()+"/latest/download/RELEASES.sig", 1024)
	if err != nil {
		return nil, err
	}
	if err := Verify(data, sig, PublicKey); err != nil {
		return nil, err
	}
	ix, err := Parse(data)
	if err != nil {
		return nil, err
	}
	var seen struct{ Sequence int64 }
	readJSON(seenPath(), &seen)
	if ix.Sequence < seen.Sequence {
		return nil, fmt.Errorf("the index is number %d, older than number %d, seen here before", ix.Sequence, seen.Sequence)
	}
	seen.Sequence = ix.Sequence
	writeJSON(seenPath(), seen)
	return ix, nil
}

var client = &http.Client{Timeout: 10 * time.Minute}

func request(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "pipefall/"+release.Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp, nil
}

// get fetches a small file.
func get(url string, limit int64) ([]byte, error) {
	resp, err := request(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%s is larger than it should be", url)
	}
	return data, err
}

// fetchBinary puts a release's binary at dst, by way of a staging file,
// unless it is there already; its SHA-256 must be sum.
func fetchBinary(url, dst, sum string) error {
	if have, err := fileSum(dst); err == nil && have == sum {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	resp, err := request(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	staging := fmt.Sprintf("%s.download-%d", dst, os.Getpid())
	f, err := os.OpenFile(staging, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 256<<20))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != sum {
		err = errors.New("the binary doesn't match the index's checksum")
	}
	if err != nil {
		os.Remove(staging)
		return err
	}
	if err := own.Replace(staging, dst); err != nil {
		os.Remove(staging)
		return err
	}
	return nil
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// trialRuns are the events of the trial run, each with what its hook runs, as this version
// knows them: a later one must still take them. They are of an agent of a type no one
// defines, so of no charge, and of a session that isn't there, so there is nothing to say.
var trialRuns = []struct {
	what, event string
	args        []string
}{
	{"a SubagentStart of no charge", `{"hook_event_name":"SubagentStart","session_id":"pipefall-trial","agent_id":"pipefall-trial",` +
		`"agent_type":"pipefall-trial-run","transcript_path":""}`, []string{"handover", "--part", "1", "--parts", "40"}},
	{"a message", `{"hook_event_name":"UserPromptSubmit","session_id":"pipefall-trial","transcript_path":"","prompt":"pipefall-trial"}`,
		[]string{"tell"}},
	{"a call that starts an agent", `{"hook_event_name":"PreToolUse","session_id":"pipefall-trial","transcript_path":"","tool_name":"Agent",` +
		`"tool_input":{"subagent_type":"pipefall-trial-run","prompt":"pipefall-trial"},"tool_use_id":"pipefall-trial"}`, []string{"tell"}},
}

// TrialRun runs a new binary as its hooks will: `version` must name its version, and with
// each of trialRuns it must print nothing and exit 0. Where one of them goes wrong, an
// agent would start with nothing, or a person's every message would be held up or
// lost. Its state goes to a scratch folder.
func TrialRun(bin, version string) error {
	scratch, err := os.MkdirTemp("", "pipefall-trial-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	project := filepath.Join(scratch, "project")
	os.MkdirAll(project, 0o755)
	env := append(os.Environ(), "PIPEFALL_STATE="+filepath.Join(scratch, "state"), "CLAUDE_PROJECT_DIR="+project)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "version")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("`version`: %v", err)
	}
	if !strings.HasPrefix(string(out), "pipefall "+version+" ") {
		return fmt.Errorf("`version` says %q", strings.TrimSpace(string(out)))
	}
	for _, r := range trialRuns {
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, bin, r.args...)
		cmd.Env, cmd.Dir = env, project
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(r.event), &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %v %s", r.what, err, strings.TrimSpace(stderr.String()))
		}
		if stdout.Len() > 0 {
			return fmt.Errorf("%s printed %d bytes", r.what, stdout.Len())
		}
	}
	return nil
}

// RunSwitch runs `pipefall switch` with args in a binary of the own copy.
func RunSwitch(bin string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, append([]string{"switch"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Due reports whether the session-start upkeep should start the automatic
// check: this build has a key, automatic updates are on, no version is on
// trial, and the last check was a day ago or more.
func Due(project string) bool {
	if PublicKey == "" || ReadPolicy(project).AutoOff != "" {
		return false
	}
	if rec, ok := own.Read(); !ok || rec.OnTrial != nil {
		return false
	}
	info, err := os.Stat(stampPath())
	return err != nil || time.Since(info.ModTime()) >= Daily
}

// StartCheck starts the automatic check, detached, so that the session
// waits for nothing. Tests replace it.
var StartCheck = func(self, project string) error {
	cmd := exec.Command(self, "update", "--auto", "--project", project)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Now is `pipefall update`: Run, unless a check is under way already.
func Now(project string) (string, error) {
	unlock, ok := tryLock(lockPath(), 30*time.Minute)
	if !ok {
		return "", errors.New("an update check is under way already")
	}
	defer unlock()
	return Run(project)
}

// Auto is the automatic check, run detached: once a day at most, whatever
// starts it; silent, its outcome recorded for `pipefall status`. A network
// failure only waits for the next day.
func Auto(project string) {
	unlock, ok := tryLock(lockPath(), 30*time.Minute)
	if !ok {
		return
	}
	defer unlock()
	if info, err := os.Stat(stampPath()); err == nil && time.Since(info.ModTime()) < Daily {
		return
	}
	if ReadPolicy(project).AutoOff != "" || PublicKey == "" {
		return
	}
	os.MkdirAll(dir(), 0o755)
	os.WriteFile(stampPath(), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
	outcome, err := Run(project)
	if err != nil {
		WriteLast(err.Error(), true)
		return
	}
	WriteLast(outcome, false)
}

// tryLock takes a lock file if no one holds it; one older than stale was
// left by a run that died.
func tryLock(path string, stale time.Duration) (func(), bool) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, true
		}
		info, statErr := os.Stat(path)
		if statErr != nil || time.Since(info.ModTime()) < stale {
			return nil, false
		}
		os.Remove(path)
	}
	return nil, false
}

// Watching takes the lock under which one upkeep judges a version on trial.
func Watching() (func(), bool) { return tryLock(watchLock(), 5*time.Minute) }

// Prune removes the binaries of versions other than keep, when no check is
// putting one in.
func Prune(keep ...string) {
	unlock, ok := tryLock(lockPath(), 30*time.Minute)
	if !ok {
		return
	}
	defer unlock()
	entries, _ := os.ReadDir(filepath.Join(own.Dir(), "bin"))
	for _, e := range entries {
		kept := false
		for _, k := range keep {
			kept = kept || e.Name() == k
		}
		if !kept && e.IsDir() {
			os.RemoveAll(filepath.Join(own.Dir(), "bin", e.Name())) // a binary still running stays, on Windows, till next time
		}
	}
}
