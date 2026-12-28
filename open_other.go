//go:build !windows && !darwin

package main

import "os/exec"

// openInBrowser hands path to the desktop environment via xdg-open. A
// headless run reports the error; the log still names the report path.
func openInBrowser(path string) error {
	cmd := exec.Command("xdg-open", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
