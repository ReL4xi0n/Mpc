package tools

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	maxCmdOutput   = 1 << 20
	defaultTimeout = 60
	maxTimeout     = 600
	psPrefix       = "[Console]::OutputEncoding=[Text.Encoding]::UTF8; "
)

// CmdResult is the outcome of RunCommand.
type CmdResult struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	TimedOut   bool   `json:"timed_out"`
	Truncated  bool   `json:"truncated"`
	DurationMs int64  `json:"duration_ms"`
}

// cappedBuffer keeps at most max bytes and silently discards the rest (while
// still reporting success so the child never blocks on a full pipe).
type cappedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	room := c.max - c.buf.Len()
	if room <= 0 {
		if len(p) > 0 {
			c.truncated = true
		}
		return len(p), nil
	}
	if len(p) > room {
		c.buf.Write(p[:room])
		c.truncated = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

// RunCommand runs command in PowerShell (default) or cmd, with empty stdin.
// On timeout or ctx cancel the whole process tree is killed and TimedOut is set.
// Invalid UTF-8 bytes in the output are replaced with U+FFFD.
func RunCommand(ctx context.Context, command, shell, cwd string, timeoutSec int) (CmdResult, error) {
	if timeoutSec <= 0 {
		timeoutSec = defaultTimeout
	}
	if timeoutSec > maxTimeout {
		timeoutSec = maxTimeout
	}
	dir := ""
	if cwd == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return CmdResult{}, err
		}
		dir = home
	} else {
		d, err := ExpandPath(cwd)
		if err != nil {
			return CmdResult{}, err
		}
		dir = d
	}

	tctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	switch strings.ToLower(shell) {
	case "", "powershell":
		cmd = exec.CommandContext(tctx, "powershell.exe", "-NoProfile", "-NonInteractive",
			"-ExecutionPolicy", "Bypass", "-Command", psPrefix+command)
		hideWindow(cmd, "")
	case "cmd":
		cmd = exec.CommandContext(tctx, "cmd.exe")
		hideWindow(cmd, `cmd.exe /d /s /c "chcp 65001>nul & `+command+`"`)
	default:
		return CmdResult{}, errors.New(`shell must be "powershell" or "cmd"`)
	}
	cmd.Dir = dir
	cmd.Stdin = nil // NUL device: reads return EOF immediately
	var stdout, stderr = &cappedBuffer{max: maxCmdOutput}, &cappedBuffer{max: maxCmdOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		hideWindow(kill, "")
		_ = kill.Run()
		return cmd.Process.Kill() // fallback; error ignored by Wait semantics if already dead
	}
	// Grandchildren that inherit the pipes could hold them open; force-close after the kill.
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return CmdResult{}, err
	}
	waitErr := cmd.Wait()
	res := CmdResult{
		Stdout:     strings.ToValidUTF8(stdout.buf.String(), "\uFFFD"),
		Stderr:     strings.ToValidUTF8(stderr.buf.String(), "\uFFFD"),
		Truncated:  stdout.truncated || stderr.truncated,
		DurationMs: time.Since(start).Milliseconds(),
		TimedOut:   tctx.Err() != nil,
	}
	var ee *exec.ExitError
	switch {
	case res.TimedOut:
		res.ExitCode = -1
	case waitErr == nil:
	case errors.As(waitErr, &ee):
		res.ExitCode = ee.ExitCode()
	case errors.Is(waitErr, exec.ErrWaitDelay):
		// process exited fine; only leftover pipe holders were cut off
	default:
		return res, waitErr
	}
	return res, nil
}
