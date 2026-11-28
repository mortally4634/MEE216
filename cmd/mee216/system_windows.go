package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	getConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	freeConsole           = kernel32.NewProc("FreeConsole")
)

// startedAsWindow reports whether the program was opened to show its window
// rather than from a terminal. Current Windows then gives it no console, as the
// manifest asks. Older Windows opens one, which is closed here.
func startedAsWindow(command string) bool {
	var ids [2]uint32
	n, _, _ := getConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	if !windowOnly(int(n), command) {
		return false
	}
	if n == 1 {
		_, _, _ = freeConsole.Call()
	}
	return true
}

func openBrowser(url string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// alert shows a message when there is no console to print to.
func alert(message string) {
	text, err1 := windows.UTF16PtrFromString(message + "\n\n(Press Ctrl+C in this box to copy it.)")
	title, err2 := windows.UTF16PtrFromString("MEE216")
	if err1 == nil && err2 == nil {
		_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONINFORMATION)
	}
}
