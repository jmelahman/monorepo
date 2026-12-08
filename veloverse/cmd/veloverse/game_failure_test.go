package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeGameLog(t *testing.T, lines ...string) string {
	t.Helper()
	dir := t.TempDir()
	logFile := gameLogPath(dir)
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// From a VM with no GPU (8 Dec): Unreal couldn't show its box, logged the text and exited 0.
var noGPULog = []string{
	"[2026.12.08-07.49.22:285][  0]LogD3D12RHI: Error: Failed to choose a D3D12 Adapter.",
	"[2026.12.08-07.49.22:287][  0]LogWindows: Error: Failed to create dialog. The specified resource type cannot be found in the image file. Error: 0x715 (1813)",
	"[2026.12.08-07.49.22:287][  0]Message dialog closed, result: Ok, title: Message, text: A D3D11-compatible GPU (Feature Level 11.0, Shader Model 5.0) is required to run the engine.",
	"[2026.12.08-07.49.22:287][  0]LogWindows: FPlatformMisc::RequestExitWithStatus(1, 0, HandleUnsupportedRHI.D3D11)",
}

func TestGameFailureMessageShowsAHiddenDialogEvenOnExitZero(t *testing.T) {
	dir := writeGameLog(t, noGPULog...)
	got := gameFailureMessage(dir, 0, time.Now())
	want := "Veloverse stopped:\n\n" +
		"A D3D11-compatible GPU (Feature Level 11.0, Shader Model 5.0) is required to run the engine." +
		"\n\nLog: " + gameLogPath(dir)
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestGameFailureMessageIgnoresAnEarlierRunsLog(t *testing.T) {
	dir := writeGameLog(t, noGPULog...)
	if got := gameFailureMessage(dir, 0, time.Now().Add(time.Minute)); got != "" {
		t.Fatalf("got %q, want no message", got)
	}
}

func TestGameFailureMessageIsQuietOnANormalExit(t *testing.T) {
	dir := writeGameLog(t, "[a][  0]LogInit: Error: something recoverable", "[a][  0]LogExit: Exiting.")
	if got := gameFailureMessage(dir, 0, time.Now()); got != "" {
		t.Fatalf("got %q, want no message", got)
	}
}

func TestGameFailureMessageFallsBackToLastErrors(t *testing.T) {
	dir := writeGameLog(t,
		"[a][  0]LogInit: Error: one",
		"[a][  0]LogInit: Display: fine",
		"[a][  0]LogInit: Error: two",
		"[a][  0]LogInit: Error: three",
		"[a][  0]LogWindows: Error: Fatal error: four",
	)
	got := gameFailureMessage(dir, 3, time.Now())
	want := "Veloverse closed unexpectedly (exit code 3).\n\n" +
		"LogInit: Error: two\nLogInit: Error: three\nLogWindows: Error: Fatal error: four" +
		"\n\nLog: " + gameLogPath(dir)
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestGameFailureMessageWithoutLog(t *testing.T) {
	dir := t.TempDir()
	got := gameFailureMessage(dir, 3, time.Now())
	want := "Veloverse closed unexpectedly (exit code 3).\n\nLog: " + gameLogPath(dir)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
