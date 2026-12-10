package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestTheFileNames(t *testing.T) {
	want := map[string]string{
		"darwin/amd64": "pipefall-darwin-amd64", "darwin/arm64": "pipefall-darwin-arm64",
		"linux/amd64": "pipefall-linux-amd64", "linux/arm64": "pipefall-linux-arm64",
		"windows/amd64": "pipefall.exe", "windows/arm64": "pipefall-windows-arm64.exe",
	}
	if len(all) != len(want) {
		t.Fatalf("%d targets, want %d", len(all), len(want))
	}
	for _, target := range all {
		if target.file() != want[target.String()] {
			t.Errorf("%s: %s, want %s", target, target.file(), want[target.String()])
		}
	}
}

func TestTheModuleAndItsPins(t *testing.T) {
	module, toolchain, err := readGoMod(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if module != "github.com/elijahmontenegro/pipefall" || !strings.HasPrefix(toolchain, "go1.") {
		t.Errorf("module %q, toolchain %q", module, toolchain)
	}
	version, err := pluginVersion(filepath.Join("..", "..", ".claude-plugin", "plugin.json"))
	if err != nil || !stampable.MatchString(version) {
		t.Errorf("plugin.json's version %q: %v", version, err)
	}

	scratch := filepath.Join(t.TempDir(), "go.mod")
	os.WriteFile(scratch, []byte("module example.com/x\n\ngo 1.27\n"), 0o644)
	if _, _, err := readGoMod(scratch); err == nil {
		t.Error("a go.mod with no toolchain line pins nothing, and should be refused")
	}
}

func TestTheTargets(t *testing.T) {
	if got, _ := parseTargets("all"); len(got) != 6 {
		t.Errorf("all: %v", got)
	}
	if got, _ := parseTargets("host"); len(got) != 1 || got[0].goos != runtime.GOOS || got[0].goarch != runtime.GOARCH {
		t.Errorf("host: %v", got)
	}
	if got, err := parseTargets("linux/arm64, windows/amd64"); err != nil || len(got) != 2 || got[1].file() != "pipefall.exe" {
		t.Errorf("a list: %v, %v", got, err)
	}
	if _, err := parseTargets("plan9/amd64"); err == nil {
		t.Error("an unknown target should be refused")
	}
}

func TestAReleaseIsItsTagFromACleanTree(t *testing.T) {
	if err := checkTag("v0.2.0", "0.2.0", "abc"); err != nil {
		t.Error(err)
	}
	if err := checkTag("v0.2.1", "0.2.0", "abc"); err == nil {
		t.Error("a tag that isn't the version should be refused")
	}
	if err := checkTag("v0.2.0", "0.2.0", "abc-dirty"); err == nil {
		t.Error("a dirty tree should be refused")
	}
}

func TestSumsAreInSha256sumsFormat(t *testing.T) {
	got := string(sums([]artifact{{name: "pipefall.exe", sum: "bb"}, {name: "pipefall-darwin-amd64", sum: "aa"}}))
	if got != "aa  pipefall-darwin-amd64\nbb  pipefall.exe\n" {
		t.Errorf("%q", got)
	}
}

// shell is a POSIX sh, or the test is skipped.
func shell(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on PATH")
	}
	return sh
}

// launcher is dist/pipefall's text.
func launcher(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "dist", "pipefall"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.ContainsRune(data, '\r') {
		t.Fatal("dist/pipefall has a carriage return: sh would read it as part of each line")
	}
	return string(data)
}

// withUname runs the launcher at path under sh with a stand-in uname that
// answers s and m. The stand-in is a shell function, read before the
// launcher, so it wins over any uname on PATH: Git for Windows' bin\sh.exe,
// the sh a Windows runner finds first, puts its own /usr/bin at the front.
func withUname(sh, path, s, m string) *exec.Cmd {
	stand := `uname() { case $1 in -s) echo "$FAKE_S" ;; -m) echo "$FAKE_M" ;; esac; }; . "$0"`
	cmd := exec.Command(sh, "-c", stand, path)
	cmd.Env = append(os.Environ(), "FAKE_S="+s, "FAKE_M="+m)
	return cmd
}

// TestTheLauncherFindsTheBuildsFiles runs the launcher under sh with a
// stand-in uname, for every platform and the names uname gives it, with its
// last line made to print the binary it would run.
func TestTheLauncherFindsTheBuildsFiles(t *testing.T) {
	sh := shell(t)
	text := launcher(t)
	if !strings.HasSuffix(text, "\nexec \"$bin\" \"$@\"\n") {
		t.Fatal("the launcher should end by exec-ing the binary")
	}
	dir := t.TempDir()
	printing := strings.TrimSuffix(text, "exec \"$bin\" \"$@\"\n") + "echo \"$bin\"\n"
	// Written by Go: Git Bash would take pipefall for pipefall.exe.
	if err := os.WriteFile(filepath.Join(dir, "pipefall"), []byte(printing), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, target := range all {
		os.WriteFile(filepath.Join(dir, target.file()), nil, 0o644)
	}

	cases := []struct{ s, m, want string }{
		{"Darwin", "x86_64", "pipefall-darwin-amd64"},
		{"Darwin", "arm64", "pipefall-darwin-arm64"},
		{"Linux", "x86_64", "pipefall-linux-amd64"},
		{"Linux", "aarch64", "pipefall-linux-arm64"},
		{"Linux", "arm64", "pipefall-linux-arm64"},
		{"MINGW64_NT-10.0-26100", "x86_64", "pipefall.exe"},
		{"MSYS_NT-10.0-26100", "x86_64", "pipefall.exe"},
		{"CYGWIN_NT-10.0", "x86_64", "pipefall.exe"},
		{"MINGW64_NT-10.0-26100", "aarch64", "pipefall-windows-arm64.exe"},
		{"FreeBSD", "amd64", ""},
		{"Linux", "armv7l", ""},
	}
	for _, c := range cases {
		cmd := withUname(sh, filepath.Join(dir, "pipefall"), c.s, c.m)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		got := strings.TrimSpace(stdout.String())
		if c.want == "" {
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), "no build for") {
				t.Errorf("%s %s: %v, %q, %q; want exit 1 and no build", c.s, c.m, err, got, stderr.String())
			}
			continue
		}
		if err != nil || filepath.Base(filepath.FromSlash(got)) != c.want {
			t.Errorf("%s %s: %v, %q, %q; want %s", c.s, c.m, err, got, stderr.String(), c.want)
		}
	}

	// A copy of the source, unbuilt: the launcher says where binaries come from.
	os.Remove(filepath.Join(dir, "pipefall-linux-amd64"))
	cmd := withUname(sh, filepath.Join(dir, "pipefall"), "Linux", "x86_64")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil || !strings.Contains(stderr.String(), "is missing") ||
		!strings.Contains(stderr.String(), "go run ./tools/build") || !strings.Contains(stderr.String(), "#plugin") {
		t.Errorf("a missing binary: %v, %q", err, stderr.String())
	}
}

// TestTheLauncherRunsTheBinaryAsAHookWould builds the binaries this machine
// runs, as the build tool does, beside a copy of the launcher, and runs
// dist/pipefall as an exec-form hook does, with no shell: on Mac and Linux
// the kernel reads the launcher's #! line, and on Windows the lookup, like
// Claude Code's, takes pipefall.exe. Then it runs the launcher under sh,
// where there is one. Each runs `version`, and a SubagentStart event of an
// agent that is no charge, which prints nothing and exits 0. Where files have
// exec bits, the binary loses its bit first and the launcher puts it back.
func TestTheLauncherRunsTheBinaryAsAHookWould(t *testing.T) {
	text := launcher(t)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	module, _, err := readGoMod(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	host := target{runtime.GOOS, runtime.GOARCH}
	builds := []target{host}
	if host.goos == "windows" && host.goarch != "amd64" {
		builds = append(builds, target{"windows", "amd64"}) // what dist/pipefall resolves to there
	}
	o := options{root: root, module: module, out: dist, toolchain: runtime.Version(), version: "9.9.9-test", commit: "c0ffee"}
	for _, b := range builds {
		if _, err := buildOne(o, b); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dist, "pipefall"), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dist, host.file())
	if runtime.GOOS != "windows" {
		os.Chmod(binary, 0o644)
	}

	claude, data, project := t.TempDir(), t.TempDir(), t.TempDir()
	env := append(os.Environ(), "CLAUDE_CONFIG_DIR="+claude, "CLAUDE_PLUGIN_DATA="+data)
	event := `{"session_id":"00000000-0000-0000-0000-000000000001","transcript_path":"` +
		filepath.ToSlash(filepath.Join(claude, "projects", "x", "s.jsonl")) + `","cwd":"` + filepath.ToSlash(project) +
		`","hook_event_name":"SubagentStart","agent_id":"a0000000000000001","agent_type":"Explore"}`
	stamp := "pipefall 9.9.9-test (commit c0ffee, " + runtime.Version() + ", "

	check := func(how string, command ...string) {
		t.Helper()
		run := func(stdin string, args ...string) (string, string, error) {
			cmd := exec.Command(command[0], append(command[1:], args...)...)
			cmd.Env, cmd.Stdin = env, strings.NewReader(stdin)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			return stdout.String(), stderr.String(), err
		}
		out, errs, err := run("", "version")
		// Run directly on Windows, dist/pipefall is pipefall.exe, whatever the
		// machine; under a Git Bash for x64 on Arm, uname says x86_64 too.
		platform := host.String() + ")\n"
		if host.goos == "windows" {
			platform = "windows/"
		}
		if err != nil || !strings.HasPrefix(out, stamp+platform) {
			t.Errorf("%s, version: %v, %q, %q; want %q", how, err, out, errs, stamp+platform)
		}
		out, errs, err = run(event, "handover", "--part", "1", "--parts", "40")
		if err != nil || out != "" || errs != "" {
			t.Errorf("%s, a non-charge SubagentStart: %v, stdout %q, stderr %q; want nothing and exit 0", how, err, out, errs)
		}
	}

	check("as a hook runs it", filepath.Join(dist, "pipefall"))
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(binary); err != nil || info.Mode()&0o111 == 0 {
			t.Errorf("the launcher should have put the binary's exec bit back: %v %v", info.Mode(), err)
		}
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		check("under sh", sh, filepath.Join(dist, "pipefall"))
	} else {
		t.Log("no sh on PATH: the launcher wasn't run under sh")
	}
}

// TestTheModuleIsThisPackagesInput: this package's tests build pipefall from
// the whole module with go build, in a process Go's test cache doesn't
// watch, so the cache would keep their result when a file of pipefall
// changed. Go's cache knows a file a test opens by its size and its time:
// opening every file of the module here makes each one an input of the
// result. Hidden folders and the builds in dist/ are no input.
func TestTheModuleIsThisPackagesInput(t *testing.T) {
	root := filepath.Join("..", "..")
	opened := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && strings.HasPrefix(name, ".") && name != ".claude-plugin" && name != ".github" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || filepath.Base(filepath.Dir(path)) == "dist" && name != "pipefall" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		opened++
		return f.Close()
	})
	if err != nil || opened < 100 {
		t.Fatalf("opened %d files of the module: %v", opened, err)
	}
}
