package tools

import (
	"os"
	"os/user"
	"path/filepath"
)

// SysInfo describes the host for remote AIs.
type SysInfo struct {
	OS       string            `json:"os"`
	Hostname string            `json:"hostname"`
	User     string            `json:"user"`
	Home     string            `json:"home"`
	Drives   []string          `json:"drives"`
	Folders  map[string]string `json:"folders"` // Desktop, Documents, Downloads
}

// SystemInfo gathers basic host facts. Failures leave fields empty.
func SystemInfo() SysInfo {
	s := SysInfo{OS: "windows", Folders: map[string]string{}}
	s.Hostname, _ = os.Hostname()
	s.Home, _ = os.UserHomeDir()
	if u, err := user.Current(); err == nil {
		s.User = u.Username
	}
	s.Drives = drives()
	for _, f := range []string{"Desktop", "Documents", "Downloads"} {
		p, err := knownFolder(f)
		if err != nil || p == "" {
			p = filepath.Join(s.Home, f) // fallback: the default, non-redirected location
		}
		s.Folders[f] = p
	}
	return s
}

// drivesFromMask turns a GetLogicalDrives bit mask (bit 0 = A:) into drive roots.
func drivesFromMask(mask uint32) []string {
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return out
}
