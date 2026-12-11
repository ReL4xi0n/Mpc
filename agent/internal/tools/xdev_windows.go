package tools

import (
	"errors"
	"syscall"
)

const errorNotSameDevice = syscall.Errno(17) // ERROR_NOT_SAME_DEVICE

func isCrossDevice(err error) bool { return errors.Is(err, errorNotSameDevice) }
