package main

import "os/exec"

func openBrowser(url string) error { return exec.Command("/usr/bin/open", url).Run() }

// alert shows a message when the program was started without a terminal.
func alert(message string) {
	// The message is passed as an argument, never as part of the script.
	_ = exec.Command("/usr/bin/osascript",
		"-e", "on run argv", "-e", `display dialog (item 1 of argv) with title "MEE216" buttons {"OK"}`,
		"-e", "end run", message).Run()
}
