//go:build !windows

package tools

import (
	"os"
	"time"
)

func createdTime(fi os.FileInfo) time.Time { return fi.ModTime() }
