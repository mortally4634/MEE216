//go:build !windows

package app

import "os/exec"

// explorerSelect is only reached on Windows.
func explorerSelect(path string) *exec.Cmd { return exec.Command("explorer.exe", path) }
