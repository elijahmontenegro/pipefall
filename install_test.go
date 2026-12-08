package pipefall

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

// TestMain lets this test binary stand in for a release's binary: run by an
// installer, it notes how it was run, and does nothing else.
func TestMain(m *testing.M) {
	if note := os.Getenv("PIPEFALL_TEST_INSTALLED"); note != "" {
		os.WriteFile(note, []byte(strings.Join(os.Args[1:], " ")), 0o644)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// installers are the one-line installers this machine can run.
func installers(t *testing.T) map[string]func(script string) *exec.Cmd {
	run := map[string]func(string) *exec.Cmd{}
	if runtime.GOOS == "windows" {
		run["install.ps1"] = func(s string) *exec.Cmd {
			return exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", s)
		}
	} else if _, err := exec.LookPath("sh"); err == nil && (runtime.GOOS == "linux" || runtime.GOOS == "darwin") {
		run["install.sh"] = func(s string) *exec.Cmd { return exec.Command("sh", s) }
	}
	if len(run) == 0 {
		t.Skip("no installer runs here")
	}
	return run
}

// keyLines are the installers' lines that hold the release key, and how
// each is written.
var keyLines = map[string]struct {
	line   *regexp.Regexp
	format string
}{
	"install.sh":  {regexp.MustCompile(`(?m)^key='[^']*'$`), "key='%s'"},
	"install.ps1": {regexp.MustCompile(`(?m)^\$key = '[^']*'$`), "$key = '%s'"},
}

// withKey is a copy of an installer carrying key in place of the one it
// ships with: "" for none.
func withKey(t *testing.T, name, key string) string {
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	k := keyLines[name]
	if n := len(k.line.FindAllIndex(data, -1)); n != 1 {
		t.Fatalf("%s has %d lines holding the release key, not one", name, n)
	}
	text := k.line.ReplaceAllLiteralString(string(data), fmt.Sprintf(k.format, key))
	path := filepath.Join(t.TempDir(), name)
	os.WriteFile(path, []byte(text), 0o755)
	return path
}

func TestTheInstallersCheckTheSignatureAndTheChecksum(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, _ := os.ReadFile(self)
	pub, priv, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(pub)
	goos := runtime.GOOS
	file := release.File(goos, runtime.GOARCH)
	sum := sha256.Sum256(binary)
	day := 24 * time.Hour
	ix := update.Index{Sequence: 3}
	for _, r := range []struct {
		version   string
		age       time.Duration
		withdrawn bool
	}{{"0.2.0", 30 * day, false}, {"0.2.5", 10 * day, false}, {"0.2.6", 9 * day, true}, {"0.3.0", day, false}, {"0.3.1", time.Hour, true}} {
		ix.Releases = append(ix.Releases, update.Release{Version: r.version, Published: time.Now().Add(-r.age),
			Withdrawn: r.withdrawn, Files: map[string]string{file: hex.EncodeToString(sum[:])}})
	}
	index := ix.Format()

	for name, command := range installers(t) {
		for _, c := range []struct {
			name, version, tamper string
			key                   bool
			fetched, ran, err     string // the binary fetched, how it was run, or why nothing was
		}{
			{"latest", "", "", true, "0.3.0", "install", ""},
			{"stable", "stable", "", true, "0.2.5", "install", ""},
			{"a version asked for", "v0.2.0", "", true, "0.2.0", "install --exact", ""},
			{"a withdrawn version", "0.3.1", "", true, "", "", "no release 0.3.1"},
			{"an altered binary", "", "binary", true, "0.3.0", "", "doesn't match the release index's checksum"},
			{"an altered index", "", "index", true, "", "", "isn't signed with pipefall's release key"},
			{"no key", "", "", false, "", "", "carries no release key"},
		} {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				var mu sync.Mutex
				var paths []string
				files := map[string][]byte{
					"/latest/download/RELEASES":     index,
					"/latest/download/RELEASES.sig": ed25519.Sign(priv, index),
				}
				for _, r := range ix.Releases {
					files["/download/v"+r.Version+"/"+file] = binary
				}
				switch c.tamper {
				case "binary":
					files["/download/v0.3.0/"+file] = append([]byte("altered"), binary...)
				case "index":
					files["/latest/download/RELEASES"] = []byte(strings.Replace(string(index), " withdrawn", "", 1))
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					paths = append(paths, r.URL.Path)
					mu.Unlock()
					if data, ok := files[r.URL.Path]; ok {
						w.Write(data)
						return
					}
					http.NotFound(w, r)
				}))
				defer srv.Close()
				k := ""
				if c.key {
					k = key
				}
				note := filepath.Join(t.TempDir(), "ran")
				cmd := command(withKey(t, name, k))
				cmd.Env = append(os.Environ(), "PIPEFALL_RELEASES="+srv.URL, "PIPEFALL_VERSION="+c.version, "PIPEFALL_TEST_INSTALLED="+note)
				began := time.Now()
				out, runErr := cmd.CombinedOutput()
				t.Logf("%s took %s", name, time.Since(began).Round(10*time.Millisecond))
				ran, _ := os.ReadFile(note)
				if string(ran) != c.ran {
					t.Errorf("the binary was run as %q, want %q; the installer said:\n%s", ran, c.ran, out)
				}
				if (runErr != nil) != (c.err != "") || c.err != "" && !strings.Contains(string(out), c.err) {
					t.Errorf("want failure %q, got %v:\n%s", c.err, runErr, out)
				}
				fetched := ""
				for _, p := range paths {
					if strings.HasPrefix(p, "/download/") {
						fetched = strings.TrimPrefix(strings.Split(p, "/")[2], "v")
					}
				}
				if fetched != c.fetched {
					t.Errorf("the binary fetched was %q, want %q (requests %v)", fetched, c.fetched, paths)
				}
				if !c.key && len(paths) != 0 {
					t.Errorf("with no key, it fetched %v", paths)
				}
			})
		}
	}
}

// TestTheWindowsInstallerRunsOnlyCommandsThatAlwaysLoad: install.ps1 runs
// its own functions and cmdlets compiled into PowerShell itself, which load
// in Windows PowerShell 5.1 and PowerShell 7 alike. A command 5.1 writes in
// script, such as Get-FileHash, doesn't load when PowerShell 7's modules come
// first on PSModulePath, as they do when pwsh starts the installer: it is
// "not recognized". Anything else is done with .NET.
func TestTheWindowsInstallerRunsOnlyCommandsThatAlwaysLoad(t *testing.T) {
	data, err := os.ReadFile("install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	compiled := map[string]bool{
		"Invoke-WebRequest": true, "Join-Path": true, "New-Item": true, "New-Object": true,
		"Out-Null": true, "Remove-Item": true, "Select-Object": true, "Sort-Object": true, "Where-Object": true,
	}
	own := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*function ([A-Za-z]+-[A-Za-z]+)`).FindAllStringSubmatch(string(data), -1) {
		own[m[1]] = true
	}
	if !own["Test-PipefallSignature"] {
		t.Fatal("found none of install.ps1's own functions")
	}
	command := regexp.MustCompile(`\b[A-Z][a-z]+-[A-Z][A-Za-z]+\b`)
	for i, line := range strings.Split(string(data), "\n") {
		code, _, _ := strings.Cut(line, "#") // the script has no # but its comments'
		for _, name := range command.FindAllString(code, -1) {
			if !own[name] && !compiled[name] {
				t.Errorf("install.ps1:%d runs %s, which may not load", i+1, name)
			}
		}
	}
}

// TestThePerlVerifier runs install.sh's Ed25519 check in perl on its own,
// as macOS runs it, where openssl can't check Ed25519.
func TestThePerlVerifier(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("no perl here")
	}
	data, _ := os.ReadFile("install.sh")
	_, rest, ok := strings.Cut(string(data), "<<'PERL'\n")
	program, _, ok2 := strings.Cut(rest, "\nPERL\n")
	if !ok || !ok2 {
		t.Fatal("install.sh has no perl verifier")
	}
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, b, 0o644)
		return p
	}
	verifier := write("verify.pl", []byte(program+"\n"))
	pub, priv, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(pub)
	msg := []byte("pipefall releases 1\nsequence 1\n")
	good := ed25519.Sign(priv, msg)
	highS := append([]byte{}, good...)
	highS[63] |= 0xf0 // S no smaller than the group's order
	for name, c := range map[string]struct {
		msg, sig []byte
		ok       bool
	}{
		"good":          {msg, good, true},
		"altered":       {append([]byte("x"), msg...), good, false},
		"another key":   {msg, ed25519.Sign(other, msg), false},
		"S too large":   {msg, highS, false},
		"short":         {msg, good[:40], false},
		"empty message": {nil, ed25519.Sign(priv, nil), true},
	} {
		began := time.Now()
		err := exec.Command("perl", verifier, key, write("msg", c.msg), write("sig", c.sig)).Run()
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
		t.Logf("%s: %s", name, time.Since(began).Round(10*time.Millisecond))
	}
}
