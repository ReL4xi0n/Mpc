package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// I2: folders come from the shell's known-folder API (OneDrive redirection aware).
func TestSystemInfoKnownFolders(t *testing.T) {
	s := SystemInfo()
	for name, id := range map[string]*windows.KNOWNFOLDERID{
		"Desktop":   windows.FOLDERID_Desktop,
		"Documents": windows.FOLDERID_Documents,
		"Downloads": windows.FOLDERID_Downloads,
	} {
		want, err := windows.KnownFolderPath(id, 0)
		require.NoError(t, err)
		require.Equal(t, want, s.Folders[name], name)
	}
	require.Contains(t, s.Drives, `C:\`)
}

func TestDrivesFromMask(t *testing.T) {
	require.Equal(t, []string{`A:\`, `C:\`, `Z:\`}, drivesFromMask(1|1<<2|1<<25))
	require.Empty(t, drivesFromMask(0))
}
