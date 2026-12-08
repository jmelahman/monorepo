package main

import (
	"errors"
	"os"
)

// errCanceled is returned when the user clicks Cancel or closes the progress window.
var errCanceled = errors.New("canceled by user")

// progressUI reports install/upgrade progress to a native GUI window on Windows
// and is a no-op on headless/CLI runs and on Linux.
type progressUI interface {
	SetTitle(title string)
	SetStatus(headline, detail string)
	// SetProgress sets overall progress in [0.0, 1.0], or < 0 for an indeterminate bar.
	SetProgress(fraction float64)
	ShowError(title, message string)
	Canceled() bool
	Close()
}

type noopUI struct{}

func (noopUI) SetTitle(string)          {}
func (noopUI) SetStatus(string, string) {}
func (noopUI) SetProgress(float64)      {}
func (noopUI) ShowError(string, string) {}
func (noopUI) Canceled() bool           { return false }
func (noopUI) Close()                   {}

func shouldShowGUI(mode string, noGUI bool) bool {
	if noGUI || os.Getenv("VELOVERSE_NO_GUI") == "1" {
		return false
	}
	return mode == "install" || mode == "upgrade"
}
