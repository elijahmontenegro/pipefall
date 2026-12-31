package update

import (
	"bufio"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/standing"
)

// TestMain lets this test binary stand in for a release in a trial run:
// with PIPEFALL_TEST_ACT set to how it should behave, it answers `version`,
// `handover` and `tell` as a release would.
func TestMain(m *testing.M) {
	if act := os.Getenv("PIPEFALL_TEST_ACT"); act != "" && len(os.Args) > 1 {
		os.Exit(actAs(act, os.Args[1]))
	}
	os.Exit(m.Run())
}

func actAs(act, command string) int {
	how, version, _ := strings.Cut(act, ":")
	switch command {
	case "version":
		if how == "lies" {
			version = "9.9.9"
		}
		fmt.Printf("pipefall %s (commit none, %s, %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	case "handover":
		io.Copy(io.Discard, bufio.NewReader(os.Stdin))
		switch how {
		case "talks":
			fmt.Print(`{"hookSpecificOutput": {}}`)
		case "fails":
			return 1
		}
	case "tell":
		event, _ := io.ReadAll(os.Stdin)
		message := strings.Contains(string(event), "UserPromptSubmit")
		switch {
		case how == "tells" && message, how == "tells at a call" && !message:
			fmt.Print(`{"systemMessage": "made"}`)
		case how == "blocks" && message, how == "blocks a call" && !message:
			return 2
		}
	}
	return 0
}

// world is a scratch Claude home with the own copy at 0.2.0 and a release
// key made for the test.
type world struct {
	home string
	priv ed25519.PrivateKey
}

func setup(t *testing.T) *world {
	t.Helper()
	w := &world{home: filepath.Join(t.TempDir(), "claude")}
	t.Setenv("CLAUDE_CONFIG_DIR", w.home)
	t.Setenv("PIPEFALL_STATE", "")
	t.Setenv("DISABLE_UPDATES", "")
	t.Setenv("DISABLE_AUTOUPDATER", "")
	os.Unsetenv("DISABLE_UPDATES")
	os.Unsetenv("DISABLE_AUTOUPDATER")
	standing.ManagedFiles = func() []string { return nil }
	pub, priv, _ := ed25519.GenerateKey(nil)
	w.priv = priv
	keyWas := PublicKey
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { PublicKey = keyWas })
	if err := own.Write(own.Record{Version: "0.2.0", Binary: own.Binary("0.2.0"), Plugin: true}); err != nil {
		t.Fatal(err)
	}
	return w
}

// served is a test server of releases, and how many requests it has had.
type served struct {
	*httptest.Server
	files    map[string][]byte
	requests atomic.Int32
}

func serve(t *testing.T, files map[string][]byte) *served {
	s := &served{files: files}
	s.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		data, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(rw, r)
			return
		}
		rw.Write(data)
	}))
	t.Cleanup(s.Close)
	t.Setenv("PIPEFALL_RELEASES", s.URL)
	return s
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

var here = release.File(runtime.GOOS, runtime.GOARCH)

// publish puts an index of releases, signed, and their binaries on s.
func (w *world) publish(s *served, sequence int64, binaries map[string][]byte, edit func(*Index)) {
	ix := &Index{Sequence: sequence}
	for version, data := range binaries {
		ix.Releases = append(ix.Releases, Release{Version: version, Published: time.Now().Add(-30 * 24 * time.Hour),
			Files: map[string]string{here: sum(data)}})
		s.files["/download/v"+version+"/"+here] = data
	}
	if edit != nil {
		edit(ix)
	}
	data := ix.Format()
	s.files["/latest/download/RELEASES"] = data
	s.files["/latest/download/RELEASES.sig"] = ed25519.Sign(w.priv, data)
}

func TestTheIndexReadsAsWritten(t *testing.T) {
	published := time.Unix(1767225600, 0).UTC()
	ix := &Index{Sequence: 7, Releases: []Release{
		{Version: "0.2.1", Published: published.Add(-time.Hour), Withdrawn: true, Files: map[string]string{"pipefall.exe": strings.Repeat("a", 64)}},
		{Version: "0.3.0", Published: published, Files: map[string]string{"pipefall.exe": strings.Repeat("b", 64), "pipefall-linux-amd64": strings.Repeat("c", 64)}},
	}}
	text := ix.Format()
	want := "pipefall releases 1\nsequence 7\nrelease 0.3.0 1767225600\nrelease 0.2.1 1767222000 withdrawn\n" +
		"file 0.3.0 pipefall-linux-amd64 " + strings.Repeat("c", 64) + "\nfile 0.3.0 pipefall.exe " + strings.Repeat("b", 64) +
		"\nfile 0.2.1 pipefall.exe " + strings.Repeat("a", 64) + "\n"
	if string(text) != want {
		t.Fatalf("the index is written as\n%s", text)
	}
	back, err := Parse(append(text, []byte("note a kind of line from a later format\n")...))
	if err != nil {
		t.Fatal(err)
	}
	if again := back.Format(); string(again) != want {
		t.Errorf("read back and written again:\n%s", again)
	}
	for name, bad := range map[string]string{
		"another header":  "pipefall releases 2\nsequence 1\n",
		"no sequence":     "pipefall releases 1\nrelease 0.3.0 1\n",
		"two sequences":   "pipefall releases 1\nsequence 1\nsequence 2\n",
		"a bad version":   "pipefall releases 1\nsequence 1\nrelease latest 1\n",
		"twice":           "pipefall releases 1\nsequence 1\nrelease 0.3.0 1\nrelease 0.3.0 2\n",
		"a bad checksum":  "pipefall releases 1\nsequence 1\nrelease 0.3.0 1\nfile 0.3.0 pipefall.exe " + strings.Repeat("g", 64) + "\n",
		"a path":          "pipefall releases 1\nsequence 1\nrelease 0.3.0 1\nfile 0.3.0 ../pipefall.exe " + strings.Repeat("a", 64) + "\n",
		"a file unlisted": "pipefall releases 1\nsequence 1\nfile 0.3.0 pipefall.exe " + strings.Repeat("a", 64) + "\n",
		"a bad mark":      "pipefall releases 1\nsequence 1\nrelease 0.3.0 1 pulled\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: read without complaint", name)
		}
	}
}

func TestAnUnsignedOrAlteredIndexIsRefused(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(pub)
	data := []byte("pipefall releases 1\nsequence 1\n")
	if err := Verify(data, ed25519.Sign(priv, data), key); err != nil {
		t.Fatalf("a signed index: %v", err)
	}
	altered := append([]byte{}, data...)
	altered[len(altered)-2] = '2'
	for name, c := range map[string]struct {
		data, sig []byte
		key       string
	}{
		"altered":         {altered, ed25519.Sign(priv, data), key},
		"another key":     {data, ed25519.Sign(other, data), key},
		"unsigned":        {data, nil, key},
		"a cut signature": {data, ed25519.Sign(priv, data)[:63], key},
		"a bad key":       {data, ed25519.Sign(priv, data), "not base64"},
	} {
		if err := Verify(c.data, c.sig, c.key); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if err := Verify(data, ed25519.Sign(priv, data), ""); err != ErrNoKey {
		t.Errorf("with no key: %v", err)
	}
}

func TestStableLatestAndWithdrawn(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	files := map[string]string{here: strings.Repeat("a", 64)}
	ix := &Index{Sequence: 1, Releases: []Release{
		{Version: "0.2.5", Published: ago(10 * 24 * time.Hour), Files: files},
		{Version: "0.2.6", Published: ago(9 * 24 * time.Hour), Withdrawn: true, Files: files},
		{Version: "0.3.0", Published: ago(2 * 24 * time.Hour), Files: files},
		{Version: "0.3.1", Published: ago(time.Hour), Withdrawn: true, Files: files},
		{Version: "0.4.0", Published: ago(time.Hour), Files: map[string]string{"pipefall-plan9-amd64": strings.Repeat("a", 64)}},
	}}
	for _, c := range []struct {
		channel string
		skip    string
		want    string
	}{
		{"latest", "", "0.3.0"},
		{"stable", "", "0.2.5"},
		{"latest", "0.3.0", "0.2.5"},
		{"stable", "0.2.5", ""},
	} {
		version := ""
		if got := ix.Choose(c.channel, here, now, func(v string) bool { return v == c.skip }); got != nil {
			version = got.Version
		}
		if version != c.want {
			t.Errorf("%s, skipping %q: %q, want %q", c.channel, c.skip, version, c.want)
		}
	}
}

func TestClaudeCodesUpdateSettings(t *testing.T) {
	w := setup(t)
	project := t.TempDir()
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	standing.ManagedFiles = func() []string { return []string{managed} }
	put := func(path string, v any) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		data, _ := json.Marshal(v)
		os.WriteFile(path, data, 0o644)
	}
	if p := ReadPolicy(project); p.Channel != "latest" || p.ChannelFrom != "" || p.AutoOff != "" || p.AllOff != "" {
		t.Errorf("with nothing set: %+v", p)
	}
	put(filepath.Join(w.home, "settings.json"), map[string]any{"autoUpdatesChannel": "stable"})
	if p := ReadPolicy(project); p.Channel != "stable" || p.ChannelFrom != "user settings" {
		t.Errorf("stable in the person's settings: %+v", p)
	}
	put(filepath.Join(project, ".claude", "settings.local.json"), map[string]any{"autoUpdatesChannel": "rc"})
	if p := ReadPolicy(project); p.Channel != "latest" || p.ChannelFrom != "local settings" {
		t.Errorf("rc in the project's local settings, over stable in the person's: %+v", p)
	}
	put(managed, map[string]any{"env": map[string]any{"DISABLE_AUTOUPDATER": " Yes "}})
	if p := ReadPolicy(project); !strings.Contains(p.AutoOff, "managed") || p.AllOff != "" {
		t.Errorf("DISABLE_AUTOUPDATER in managed settings: %+v", p)
	}
	put(filepath.Join(w.home, "remote-settings.json"), map[string]any{"env": map[string]any{"DISABLE_UPDATES": true}})
	if p := ReadPolicy(project); !strings.Contains(p.AllOff, "server-managed") {
		t.Errorf("DISABLE_UPDATES in server-managed settings: %+v", p)
	}
	os.Remove(managed)
	os.Remove(filepath.Join(w.home, "remote-settings.json"))
	t.Setenv("DISABLE_AUTOUPDATER", "on")
	if p := ReadPolicy(project); p.AutoOff != "DISABLE_AUTOUPDATER in the environment" {
		t.Errorf("in the environment: %+v", p)
	}
	for v, want := range map[any]bool{"1": true, "TRUE": true, "on": true, true: true, float64(1): true,
		"0": false, "false": false, "": false, "off": false, false: false, nil: false, "disable": false} {
		if truthy(v) != want {
			t.Errorf("truthy(%#v) = %v", v, !want)
		}
	}
}

func TestAnAlteredBinaryIsRefused(t *testing.T) {
	w := setup(t)
	s := serve(t, map[string][]byte{})
	w.publish(s, 1, map[string][]byte{"0.3.0": []byte("the release as signed")}, nil)
	s.files["/download/v0.3.0/"+here] = []byte("something else")
	if _, err := Run(""); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("an altered binary: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(own.Binary("0.3.0"))); len(entries) != 0 {
		t.Errorf("the altered binary was left: %v", entries)
	}
	if rec, _ := own.Read(); rec.Version != "0.2.0" {
		t.Errorf("the own copy is %s now", rec.Version)
	}
	// And an index signed by another key.
	_, w.priv, _ = ed25519.GenerateKey(nil)
	w.publish(s, 2, map[string][]byte{"0.3.0": []byte("x")}, nil)
	if _, err := Run(""); err == nil || !strings.Contains(err.Error(), "isn't signed") {
		t.Errorf("an index signed by another key: %v", err)
	}
}

func TestAnOlderIndexIsRefused(t *testing.T) {
	w := setup(t)
	s := serve(t, map[string][]byte{})
	w.publish(s, 5, nil, nil)
	if _, err := FetchIndex(); err != nil {
		t.Fatal(err)
	}
	w.publish(s, 4, nil, nil)
	if _, err := FetchIndex(); err == nil || !strings.Contains(err.Error(), "older") {
		t.Errorf("an older index: %v", err)
	}
}

func TestWithNoKeyNothingIsFetched(t *testing.T) {
	setup(t)
	PublicKey = ""
	s := serve(t, map[string][]byte{})
	if _, err := Run(""); err != ErrNoKey {
		t.Errorf("Run with no key: %v", err)
	}
	if Due("") {
		t.Error("with no key, a check is due")
	}
	Auto("")
	if n := s.requests.Load(); n != 0 {
		t.Errorf("with no key, %d requests were made", n)
	}
}

// TestOnceADayAndANetworkFailureIsHarmless: the first check is due; it
// fails on the network, silently, and none is due again until a day later.
func TestOnceADayAndANetworkFailureIsHarmless(t *testing.T) {
	setup(t)
	s := serve(t, map[string][]byte{})
	s.Close() // the network fails
	if !Due("") {
		t.Fatal("the first check isn't due")
	}
	settings := filepath.Join(own.Dir(), "..", "settings.json")
	Auto("")
	last, ok := ReadLast()
	if !ok || !last.Failed || last.Outcome == "" {
		t.Errorf("the failure should be recorded for status: %+v %v", last, ok)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Error("a failed check wrote settings")
	}
	if _, err := os.Stat(filepath.Join(own.State(), "errors.log")); !os.IsNotExist(err) {
		t.Error("a failed check wrote to errors.log, which check reports to the person")
	}
	if Due("") {
		t.Error("a check is due again within the day")
	}
	live := serve(t, map[string][]byte{})
	Auto("")
	if n := live.requests.Load(); n != 0 {
		t.Errorf("a second check within the day made %d requests", n)
	}
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(stampPath(), old, old)
	if !Due("") {
		t.Error("a day later, no check is due")
	}
}

func TestTheOffSwitches(t *testing.T) {
	w := setup(t)
	s := serve(t, map[string][]byte{})
	w.publish(s, 1, nil, nil)
	os.WriteFile(filepath.Join(w.home, "settings.json"), []byte(`{"env": {"DISABLE_AUTOUPDATER": "1"}}`), 0o644)
	if Due("") {
		t.Error("with DISABLE_AUTOUPDATER, an automatic check is due")
	}
	os.Remove(stampPath())
	Auto("")
	if n := s.requests.Load(); n != 0 {
		t.Errorf("with DISABLE_AUTOUPDATER, the automatic check made %d requests", n)
	}
	if _, err := Run(""); err != nil || s.requests.Load() == 0 {
		t.Errorf("with DISABLE_AUTOUPDATER, `pipefall update` still checks: %v", err)
	}
	os.WriteFile(filepath.Join(w.home, "settings.json"), []byte(`{"env": {"DISABLE_UPDATES": "true"}}`), 0o644)
	if p := ReadPolicy(""); p.AllOff == "" || p.AutoOff == "" || Due("") {
		t.Errorf("DISABLE_UPDATES turns off both: %+v", p)
	}
}

func TestTheTrialRun(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for act, ok := range map[string]bool{"good:0.3.0": true, "lies:0.3.0": false, "talks:0.3.0": false, "fails:0.3.0": false,
		"tells:0.3.0": false, "tells at a call:0.3.0": false, "blocks:0.3.0": false, "blocks a call:0.3.0": false} {
		t.Setenv("PIPEFALL_TEST_ACT", act)
		if err := TrialRun(self, "0.3.0"); (err == nil) != ok {
			t.Errorf("%s: %v", act, err)
		}
	}
}
