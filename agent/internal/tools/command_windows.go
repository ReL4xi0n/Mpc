package tools

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// hideWindow makes the child run without a console window. A non-empty
// rawCmdLine replaces Go's argument quoting (needed for cmd.exe /s /c "...").
func hideWindow(cmd *exec.Cmd, rawCmdLine string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
		CmdLine:       rawCmdLine,
	}
}
