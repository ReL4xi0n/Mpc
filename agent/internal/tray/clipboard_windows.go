package tray

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The clipboard is set through the Win32 API directly so that copied secrets (the API key)
// never appear in a child process command line.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGetClipboardData = user32.NewProc("GetClipboardData")

	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalFree   = kernel32.NewProc("GlobalFree")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	procMoveMemory   = kernel32.NewProc("RtlMoveMemory")
	procLstrlenW     = kernel32.NewProc("lstrlenW")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

// openClipboard retries for up to ~1 s: another program may hold the clipboard briefly.
func openClipboard() error {
	var err error
	for i := 0; i < 20; i++ {
		r, _, e := procOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		err = e
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("clipboard: OpenClipboard: %w", err)
}

// CopyText puts s on the clipboard as CF_UNICODETEXT.
func CopyText(s string) error {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	size := uintptr(len(u)) * unsafe.Sizeof(u[0]) // includes the terminating NUL

	// Open, set and close on one OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := openClipboard(); err != nil {
		return err
	}
	defer procCloseClipboard.Call()

	if r, _, e := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("clipboard: EmptyClipboard: %w", e)
	}
	h, _, e := procGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		return fmt.Errorf("clipboard: GlobalAlloc: %w", e)
	}
	p, _, e := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("clipboard: GlobalLock: %w", e)
	}
	// Copy with RtlMoveMemory: p is a uintptr from a syscall and must not become an unsafe.Pointer.
	procMoveMemory.Call(p, uintptr(unsafe.Pointer(&u[0])), size)
	procGlobalUnlock.Call(h)
	if r, _, e := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		procGlobalFree.Call(h) // ownership passes to the system only on success
		return fmt.Errorf("clipboard: SetClipboardData: %w", e)
	}
	return nil
}

// readText returns the clipboard's CF_UNICODETEXT content (used by tests).
func readText() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(); err != nil {
		return "", err
	}
	defer procCloseClipboard.Call()
	h, _, e := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", fmt.Errorf("clipboard: GetClipboardData: %w", e)
	}
	p, _, e := procGlobalLock.Call(h)
	if p == 0 {
		return "", fmt.Errorf("clipboard: GlobalLock: %w", e)
	}
	defer procGlobalUnlock.Call(h)
	n, _, _ := procLstrlenW.Call(p)
	if n == 0 {
		return "", errors.New("clipboard: empty")
	}
	buf := make([]uint16, n)
	procMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), p, n*2)
	return windows.UTF16ToString(buf), nil
}
