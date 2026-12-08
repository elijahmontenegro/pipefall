package userpath

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// scratchKey makes a key of its own under HKEY_CURRENT_USER\Software for one
// test, and deletes it after.
func scratchKey(t *testing.T) Registry {
	t.Helper()
	name := fmt.Sprintf(`Software\pipefall-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	key, _ := syscall.UTF16PtrFromString(name)
	var h syscall.Handle
	var disposition uint32
	const keyAllAccess = 0xf003f
	ret, _, _ := regCreateKeyEx.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(key)), 0, 0, 0,
		keyAllAccess, 0, uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&disposition)))
	if ret != 0 {
		t.Fatalf("making a scratch key: %v", syscall.Errno(ret))
	}
	syscall.RegCloseKey(h)
	t.Cleanup(func() {
		if ret, _, _ := regDeleteKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(key))); ret != 0 {
			t.Errorf("deleting the scratch key %s: %v", name, syscall.Errno(ret))
		}
	})
	return Registry{Key: name}
}

// TestTheRegistryStore runs Add and Remove through the registry itself, on a
// scratch key; the real user Path is read before and after, never written,
// and must be as it was.
func TestTheRegistryStore(t *testing.T) {
	real, realKind, realOK, realErr := Registry{Key: "Environment"}.Get()
	t.Cleanup(func() {
		now, kind, ok, err := Registry{Key: "Environment"}.Get()
		if now != real || kind != realKind || ok != realOK || (err == nil) != (realErr == nil) {
			t.Error("the real user Path changed during the test")
		}
	})
	n := broadcasts(t)
	r := scratchKey(t)
	if _, _, ok, err := r.Get(); ok || err != nil {
		t.Fatalf("a new key has a Path: %v %v", ok, err)
	}
	e, err := Add(r, folder)
	if err != nil || e == nil || !e.Created {
		t.Fatalf("%+v %v", e, err)
	}
	value, kind, ok, err := r.Get()
	if value != folder || kind != ExpandString || !ok || err != nil {
		t.Errorf("the scratch Path: %q type %d %v %v", value, kind, ok, err)
	}
	if err := Remove(r, *e); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := r.Get(); ok {
		t.Error("the Path value pipefall made is still there")
	}

	// A long value of the person's, of plain string type, comes back exactly.
	long := `C:\Windows;`
	for i := 0; i < 200; i++ {
		long += fmt.Sprintf(`C:\tools\t%03d;`, i)
	}
	if err := r.Set(long, String); err != nil {
		t.Fatal(err)
	}
	e, _ = Add(r, folder)
	Remove(r, *e)
	if value, kind, _, _ := r.Get(); value != long || kind != String {
		t.Errorf("a long Path came back as %d characters of type %d", len(value), kind)
	}
	if *n != 4 {
		t.Errorf("%d broadcasts, want 4", *n)
	}
}
