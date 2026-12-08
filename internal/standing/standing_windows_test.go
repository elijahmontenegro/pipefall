package standing

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestAClaimThatCantBeReadIsNotTaken: a claim Windows won't open for a
// moment (being replaced, or scanned) is waited for, never taken for no
// claim: else a second binary would claim the event too.
func TestAClaimThatCantBeReadIsNotTaken(t *testing.T) {
	scratch(t)
	if mine, err := claimAs("agent-z", time.Hour, "/a"); !mine || err != nil {
		t.Fatalf("the first claim: %v %v", mine, err)
	}
	name, _ := syscall.UTF16PtrFromString(filepath.Join(claimsDir(), "agent-z"))
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { syscall.CloseHandle(h) })
	if mine, err := claimAs("agent-z", time.Hour, "/b"); mine || err != nil {
		t.Errorf("another binary, the claim held unreadable: %v %v; want false: /a claimed it", mine, err)
	}
	if mine, _ := claimAs("agent-z", time.Hour, "/a"); !mine {
		t.Error("the claim no longer names /a")
	}
}
