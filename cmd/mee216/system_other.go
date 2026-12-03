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

//go:build !windows && !darwin

package main

import (
	"errors"
	"os"
	"os/exec"
	"time"
)

func openBrowser(url string) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("there is no graphical desktop")
	}
	var last error = errors.New("no way to open a browser was found")
	for _, command := range [][]string{{"xdg-open"}, {"gio", "open"}, {"sensible-browser"}, {"x-www-browser"}} {
		path, err := exec.LookPath(command[0])
		if err != nil {
			continue
		}
		c := exec.Command(path, append(command[1:], url)...)
		if last = c.Start(); last != nil {
			continue
		}
		// Some openers stay running as long as the browser does.
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		select {
		case last = <-done:
			if last == nil {
				return nil
			}
		case <-time.After(3 * time.Second):
			return nil
		}
	}
	return last
}

func alert(string) {}

// startedAsWindow is not needed here: there is no way to show an alert.
func startedAsWindow(string) bool { return false }
