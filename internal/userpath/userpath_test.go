package userpath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// memory is a Path value in memory.
type memory struct {
	value string
	kind  uint32
	ok    bool
	sets  int
}

func (m *memory) Get() (string, uint32, bool, error) { return m.value, m.kind, m.ok, nil }
func (m *memory) Set(v string, k uint32) error {
	m.value, m.kind, m.ok = v, k, true
	m.sets++
	return nil
}
func (m *memory) Delete() error { m.value, m.kind, m.ok = "", 0, false; return nil }

func broadcasts(t *testing.T) *int {
	n := 0
	was := Broadcast
	Broadcast = func() { n++ }
	t.Cleanup(func() { Broadcast = was })
	return &n
}

const folder = `C:\Users\someone\.claude\pipefall`

func TestAddedAndRemovedThePathIsAsItWas(t *testing.T) {
	for name, m := range map[string]*memory{
		"two entries":       {value: `C:\a;C:\b`, kind: ExpandString, ok: true},
		"a trailing ;":      {value: `C:\a;%USERPROFILE%\bin;`, kind: ExpandString, ok: true},
		"a plain string":    {value: `C:\a`, kind: String, ok: true},
		"an empty value":    {value: ``, kind: ExpandString, ok: true},
		"no value at first": {},
	} {
		t.Run(name, func(t *testing.T) {
			n := broadcasts(t)
			before := *m
			e, err := Add(m, folder)
			if err != nil || e == nil {
				t.Fatalf("%v %v", e, err)
			}
			if !On(m.value, folder) || !strings.HasSuffix(m.value, folder) || strings.Contains(m.value, ";;") {
				t.Errorf("the Path after: %q", m.value)
			}
			if !before.ok && (m.kind != ExpandString || !e.Created) {
				t.Errorf("a new Path value should be an expandable string, and noted as made: %d %+v", m.kind, e)
			}
			if before.ok && m.kind != before.kind {
				t.Errorf("the value's type changed from %d to %d", before.kind, m.kind)
			}
			if again, _ := Add(m, folder); again != nil {
				t.Error("adding it twice added it twice")
			}
			if err := Remove(m, *e); err != nil {
				t.Fatal(err)
			}
			if m.value != before.value || m.ok != before.ok {
				t.Errorf("the Path is %q (exists %v), not %q (exists %v)", m.value, m.ok, before.value, before.ok)
			}
			if *n != 2 {
				t.Errorf("%d broadcasts, want one for each change", *n)
			}
		})
	}
}

func TestAFolderOnThePathAlreadyIsLeftAndNotTaken(t *testing.T) {
	broadcasts(t)
	t.Setenv("PIPEFALL_TEST_HOME", `C:\Users\someone`)
	for _, value := range []string{
		`C:\a;c:\users\SOMEONE\.claude\pipefall\`,
		`%PIPEFALL_TEST_HOME%\.claude\pipefall;C:\b`,
		` C:\Users\someone\.claude\pipefall ;C:\b`,
	} {
		m := &memory{value: value, kind: ExpandString, ok: true}
		if e, err := Add(m, folder); e != nil || err != nil || m.sets != 0 {
			t.Errorf("%q: a folder already on the Path was added again: %+v %v", value, e, err)
		}
	}
}

func TestAPathChangedSinceLosesOnlyPipefallsEntry(t *testing.T) {
	broadcasts(t)
	m := &memory{value: `C:\a`, kind: ExpandString, ok: true}
	e, _ := Add(m, folder)
	m.value += `;C:\later`
	if err := Remove(m, *e); err != nil {
		t.Fatal(err)
	}
	if m.value != `C:\a;C:\later` {
		t.Errorf("the Path is %q", m.value)
	}
	// Taken out by the person already: nothing changes.
	sets := m.sets
	if err := Remove(m, *e); err != nil || m.sets != sets {
		t.Errorf("removing what isn't there changed the Path: %v", err)
	}
}

func TestTheLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "claude", "pipefall", "pipefall")
	os.MkdirAll(filepath.Dir(target), 0o755)
	os.WriteFile(target, []byte("binary"), 0o755)
	link := filepath.Join(dir, "home", ".local", "bin", "pipefall")
	made, err := Link(link, target)
	if err != nil {
		if _, ok := err.(*os.LinkError); ok {
			t.Skipf("symbolic links can't be made here: %v", err)
		}
		t.Fatal(err)
	}
	if len(made) != 3 || made[0] != filepath.Join(dir, "home") || made[2] != filepath.Dir(link) {
		t.Errorf("the folders made: %v", made)
	}
	if again, err := Link(link, target); err != nil || len(again) != 0 {
		t.Errorf("linking again: %v %v", again, err)
	}
	if err := Unlink(link, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error("a link to something else was taken out")
	}
	if err := Unlink(link, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("the link is still there")
	}

	// Something of the person's there is left alone.
	os.WriteFile(link, []byte("theirs"), 0o755)
	if _, err := Link(link, target); err == nil {
		t.Error("a file of the person's was taken for pipefall's link")
	}
	if data, _ := os.ReadFile(link); string(data) != "theirs" {
		t.Error("the person's file changed")
	}
}
