package tools

import (
	"os"
	"os/user"
	"path/filepath"
)

// SysInfo describes the host for remote AIs.
type SysInfo struct {
	OS       string
	Hostname string
	User     string
	Home     string
	Drives   []string
	Folders  map[string]string // Desktop, Documents, Downloads
}

// SystemInfo gathers basic host facts. Failures leave fields empty.
func SystemInfo() SysInfo {
	s := SysInfo{OS: "windows", Folders: map[string]string{}}
	s.Hostname, _ = os.Hostname()
	s.Home, _ = os.UserHomeDir()
	if u, err := user.Current(); err == nil {
		s.User = u.Username
	}
	for c := 'A'; c <= 'Z'; c++ {
		d := string(c) + `:\`
		if _, err := os.Stat(d); err == nil {
			s.Drives = append(s.Drives, d)
		}
	}
	for _, f := range []string{"Desktop", "Documents", "Downloads"} {
		s.Folders[f] = filepath.Join(s.Home, f)
	}
	return s
}
