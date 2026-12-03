// This file is part of "MEE216"
//
// Copyright (C) 2026 mortally4634
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version, with the HWABAG License Modifier applied.
//
// The HWABAG License Modifier requires the inclusion of an additional image (HWABAG.png)
// in the top level this software's directory tree. This content is clearly
// separable from functional elements and does not restrict user freedoms.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.
//
// Modifier text is available in LICENSE file provided with this software

package main

import (
	"os"
	"os/exec"

	"golang.org/x/term"
)

// startedAsWindow reports whether the program was opened from the desktop.
func startedAsWindow(command string) bool {
	sharing := 0
	if term.IsTerminal(int(os.Stdin.Fd())) {
		sharing = 2 // the terminal's shell and this program
	}
	return windowOnly(sharing, command)
}

func openBrowser(url string) error { return exec.Command("/usr/bin/open", url).Run() }

// alert shows a message when the program was started without a terminal.
func alert(message string) {
	// The message is passed as an argument, never as part of the script.
	_ = exec.Command("/usr/bin/osascript",
		"-e", "on run argv", "-e", `display dialog (item 1 of argv) with title "MEE216" buttons {"OK"}`,
		"-e", "end run", message).Run()
}
