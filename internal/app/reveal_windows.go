package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func explorerSelect(path string) *exec.Cmd {
	explorer := filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
	c := exec.Command(explorer)
	// Explorer has its own argument rules: the path alone must be quoted.
	// Windows file names cannot contain quotation marks.
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return c
}
