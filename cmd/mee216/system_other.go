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
