package tools

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSystemInfo(t *testing.T) {
	s := SystemInfo()
	home, _ := os.UserHomeDir()
	require.Equal(t, home, s.Home)
	require.Contains(t, s.Drives, "C:\\")
	require.Contains(t, s.Folders, "Desktop")
	require.Contains(t, s.Folders, "Documents")
	require.Contains(t, s.Folders, "Downloads")
	require.NotEmpty(t, s.Hostname)
}
