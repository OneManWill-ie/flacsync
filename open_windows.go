//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// openInBrowser hands path to whatever program owns .html. The shell runs
// without a console window; "" is the window title `start` expects before the
// path, so a path starting with a quote is not mistaken for one.
func openInBrowser(path string) error {
	cmd := exec.Command("cmd", "/c", "start", "", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
