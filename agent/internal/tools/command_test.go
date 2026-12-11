package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunCommandTurkishOutput(t *testing.T) {
	r, err := RunCommand(context.Background(), `Write-Output "ğüşİ"`, "powershell", "", 30)
	require.NoError(t, err)
	require.Equal(t, "ğüşİ", strings.TrimSpace(r.Stdout))
	require.Equal(t, 0, r.ExitCode)
}

func TestRunCommandExitCodeAndStderr(t *testing.T) {
	r, err := RunCommand(context.Background(), "echo hata 1>&2 & exit /b 3", "cmd", "", 30)
	require.NoError(t, err)
	require.Equal(t, 3, r.ExitCode)
	require.Contains(t, r.Stderr, "hata")
}

func TestRunCommandCwd(t *testing.T) {
	dir := t.TempDir()
	r, err := RunCommand(context.Background(), "(Get-Location).Path", "powershell", dir, 30)
	require.NoError(t, err)
	require.True(t, strings.EqualFold(filepath.Base(dir), filepath.Base(strings.TrimSpace(r.Stdout))), r.Stdout)
}

func TestRunCommandTimeoutKillsTree(t *testing.T) {
	r, err := RunCommand(context.Background(), `Start-Sleep 30`, "powershell", "", 1)
	require.NoError(t, err)
	require.True(t, r.TimedOut)
	require.Less(t, r.DurationMs, int64(5000))
}

func TestRunCommandTimeoutWithInheritingChild(t *testing.T) {
	// A grandchild that inherits the pipes must not keep RunCommand blocked.
	r, err := RunCommand(context.Background(), `cmd /c "ping -n 30 127.0.0.1"`, "powershell", "", 1)
	require.NoError(t, err)
	require.True(t, r.TimedOut)
	require.Less(t, r.DurationMs, int64(6000))
}

func TestRunCommandOutputCap(t *testing.T) {
	r, err := RunCommand(context.Background(), `1..400000 | % { "xxxxxxxxxx" }`, "powershell", "", 120)
	require.NoError(t, err)
	require.LessOrEqual(t, len(r.Stdout), 1<<20)
	require.True(t, r.Truncated)
}

func TestRunCommandBadCwd(t *testing.T) {
	_, err := RunCommand(context.Background(), "echo hi", "cmd", `C:\definitely\not\here`, 5)
	require.Error(t, err)
}
