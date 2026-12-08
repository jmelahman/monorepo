//go:build !windows

package main

func startProgressUI(mode string) progressUI {
	return noopUI{}
}

func showErrorDialog(title, message string) {}
