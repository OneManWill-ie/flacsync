// Package tray is the user interface: an icon, a warnings item that appears
// when something needs attention, a disabled status line, and the menu
// actions. It has no window toolkit of its own; the warnings report is an
// HTML file the app opens in the browser.
package tray

import (
	"fmt"

	"github.com/getlantern/systray"

	"flacsync/internal/icon"
	"flacsync/internal/state"
)

// Actions are the callbacks the tray invokes. Any of them may be nil.
type Actions struct {
	// TogglePause flips the pause flag and returns the new value.
	TogglePause func() bool
	// PhoneSync says whether phone edits are being written into the lossless
	// library when the tray opens; TogglePhoneSync flips it and returns the
	// new value.
	PhoneSync       bool
	TogglePhoneSync func() bool
	// Rescan triggers a full diff of both libraries.
	Rescan func()
	// Settings opens the folder pickers.
	Settings func()
	// ShowWarnings opens the warnings report.
	ShowWarnings func()
	// Quit shuts the engine down. Called on the systray exit path.
	Quit func()
}

// Run takes over the calling goroutine and does not return until the user
// quits. It must be called from the main goroutine: on macOS and Windows the
// tray has to own the main thread.
func Run(st *state.State, a Actions) {
	systray.Run(func() { onReady(st, a) }, func() {
		if a.Quit != nil {
			a.Quit()
		}
	})
}

// Quit asks the tray to tear itself down, which unblocks Run.
func Quit() { systray.Quit() }

func onReady(st *state.State, a Actions) {
	systray.SetIcon(icon.Data())
	systray.SetTooltip("FLAC \u2192 Opus sync engine")

	mWarnings := systray.AddMenuItem("Warnings", "Problems the engine ran into")
	mWarnings.Hide()

	mStatus := systray.AddMenuItem(st.Status(), "Current engine state")
	mStatus.Disable()

	// The warnings item only shows up when there is something to report; the
	// state manager pushes the count, the tray never has to poll.
	updateWarnings := func(n int) {
		switch {
		case n <= 0:
			mWarnings.Hide()
		case n == 1:
			mWarnings.SetTitle("1 warning")
			mWarnings.Show()
		default:
			mWarnings.SetTitle(fmt.Sprintf("%d warnings", n))
			mWarnings.Show()
		}
	}
	updateWarnings(len(st.Warnings()))
	go func() {
		for n := range st.WarningUpdates() {
			updateWarnings(n)
		}
	}()

	systray.AddSeparator()
	mPause := systray.AddMenuItem("Pause", "Stop starting new conversions")
	mRescan := systray.AddMenuItem("Rescan library", "Diff both libraries now")
	mPhone := systray.AddMenuItemCheckbox("Copy phone edits to lossless",
		"Write ratings, titles and lyrics changed on the phone into the lossless library", a.PhoneSync)
	mSettings := systray.AddMenuItem("Settings\u2026", "Choose the four library folders")

	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Quit", "Stop the engine and exit")

	// The status label is driven entirely by the state manager's channel, so
	// no part of the pipeline needs a reference to the menu item.
	go func() {
		for text := range st.Updates() {
			mStatus.SetTitle(text)
		}
	}()

	go func() {
		for {
			select {
			case <-mPause.ClickedCh:
				if a.TogglePause == nil {
					continue
				}
				if a.TogglePause() {
					mPause.SetTitle("Resume")
				} else {
					mPause.SetTitle("Pause")
				}

			case <-mPhone.ClickedCh:
				if a.TogglePhoneSync == nil {
					continue
				}
				if a.TogglePhoneSync() {
					mPhone.Check()
				} else {
					mPhone.Uncheck()
				}

			case <-mRescan.ClickedCh:
				if a.Rescan != nil {
					go a.Rescan()
				}

			case <-mSettings.ClickedCh:
				if a.Settings != nil {
					go a.Settings()
				}

			case <-mWarnings.ClickedCh:
				if a.ShowWarnings != nil {
					go a.ShowWarnings()
				}

			case <-mQuit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}
