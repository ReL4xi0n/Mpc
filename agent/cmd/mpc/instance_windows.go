package main

import (
	"errors"
	"sync"

	"golang.org/x/sys/windows"
)

// acquireSingleInstance creates the named mutex. ok is false when another process (or an
// earlier unreleased call) already holds the name. release closes the handle; it is idempotent.
func acquireSingleInstance(name string) (release func(), ok bool, err error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateMutex(nil, false, p)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return func() {}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var once sync.Once
	return func() { once.Do(func() { _ = windows.CloseHandle(h) }) }, true, nil
}
