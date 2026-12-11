package tools

import (
	"errors"

	"golang.org/x/sys/windows"
)

// drives lists the drive roots from the logical-drive bit mask; unlike stat'ing
// A:–Z:, this never touches (and so never stalls on) disconnected network drives.
func drives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	return drivesFromMask(mask)
}

// knownFolder resolves Desktop, Documents or Downloads through the shell, which
// honours folder redirection (for example OneDrive\Masaüstü).
func knownFolder(name string) (string, error) {
	ids := map[string]*windows.KNOWNFOLDERID{
		"Desktop":   windows.FOLDERID_Desktop,
		"Documents": windows.FOLDERID_Documents,
		"Downloads": windows.FOLDERID_Downloads,
	}
	id, ok := ids[name]
	if !ok {
		return "", errors.New("unknown folder")
	}
	return windows.KnownFolderPath(id, 0)
}
