//go:build !windows

package tools

import "errors"

func drives() []string { return nil }

func knownFolder(string) (string, error) { return "", errors.New("not supported") }
