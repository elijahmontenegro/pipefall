package userpath

import (
	"syscall"
	"unsafe"
)

// User is the user's Path: HKEY_CURRENT_USER\Environment, value Path. Tests
// replace it, and never use it.
var User Store = Registry{Key: "Environment"}

// Broadcast tells running programs, Explorer among them, that the user's
// environment changed, so that programs started afterwards see the new
// Path. Tests replace it.
var Broadcast = broadcast

var (
	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	regSetValueEx      = advapi32.NewProc("RegSetValueExW")
	regDeleteValue     = advapi32.NewProc("RegDeleteValueW")
	regCreateKeyEx     = advapi32.NewProc("RegCreateKeyExW")
	regDeleteKey       = advapi32.NewProc("RegDeleteKeyW")
	user32             = syscall.NewLazyDLL("user32.dll")
	sendMessageTimeout = user32.NewProc("SendMessageTimeoutW")
)

// Registry is the Path value of a key under HKEY_CURRENT_USER.
type Registry struct{ Key string }

func (r Registry) open(access uint32) (syscall.Handle, error) {
	key, err := syscall.UTF16PtrFromString(r.Key)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	return h, syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, key, 0, access, &h)
}

var pathName, _ = syscall.UTF16PtrFromString("Path")

// Get reads the value.
func (r Registry) Get() (string, uint32, bool, error) {
	h, err := r.open(syscall.KEY_QUERY_VALUE)
	if err != nil {
		return "", 0, false, err
	}
	defer syscall.RegCloseKey(h)
	var kind, size uint32
	for {
		buf := make([]uint16, size/2+1)
		err := syscall.RegQueryValueEx(h, pathName, nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &size)
		switch {
		case err == syscall.ERROR_FILE_NOT_FOUND:
			return "", 0, false, nil
		case err == syscall.ERROR_MORE_DATA:
			continue // size now says how much
		case err != nil:
			return "", 0, false, err
		case kind != String && kind != ExpandString:
			return "", kind, true, syscall.Errno(13) // ERROR_INVALID_DATA: not a string
		}
		return syscall.UTF16ToString(buf[:size/2]), kind, true, nil
	}
}

// Set writes the value, as a string of the registry type kind.
func (r Registry) Set(value string, kind uint32) error {
	data, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	h, err := r.open(syscall.KEY_SET_VALUE)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(h)
	ret, _, _ := regSetValueEx.Call(uintptr(h), uintptr(unsafe.Pointer(pathName)), 0, uintptr(kind),
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	if ret != 0 {
		return syscall.Errno(ret)
	}
	return nil
}

// Delete deletes the value.
func (r Registry) Delete() error {
	h, err := r.open(syscall.KEY_SET_VALUE)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(h)
	if ret, _, _ := regDeleteValue.Call(uintptr(h), uintptr(unsafe.Pointer(pathName))); ret != 0 && ret != uintptr(syscall.ERROR_FILE_NOT_FOUND) {
		return syscall.Errno(ret)
	}
	return nil
}

func broadcast() {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
	)
	env, _ := syscall.UTF16PtrFromString("Environment")
	var result uintptr
	sendMessageTimeout.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(env)),
		smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
}
