//go:build windows

package main

import (
	"path/filepath"
	"runtime"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
)

// Window messages must be handled on the thread that created the window, so
// pin the main goroutine to the main thread before anything else runs.
func init() { runtime.LockOSThread() }

var user32 = windows.NewLazySystemDLL("user32.dll")

// enableDPIAwareness tells Windows the app scales itself, so the window is
// rendered sharply on high-resolution displays instead of being stretched.
// It must run before the first window is created.
func enableDPIAwareness() {
	proc := user32.NewProc("SetProcessDpiAwarenessContext")
	if proc.Find() != nil {
		return // Windows older than 10 version 1703
	}
	const perMonitorAwareV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	_, _, _ = proc.Call(perMonitorAwareV2)
}

func systemDPI() uint {
	proc := user32.NewProc("GetDpiForSystem")
	if proc.Find() != nil {
		return 96
	}
	dpi, _, _ := proc.Call()
	if dpi < 96 {
		return 96
	}
	return uint(dpi)
}

// runWindow shows the UI in the app's own window and blocks until it is
// closed. It returns false when no window could be created, which happens
// when the WebView2 runtime is not installed.
func runWindow(url string) (shown bool) {
	defer func() {
		if recover() != nil {
			shown = false
		}
	}()

	enableDPIAwareness()

	// An elevated and a normal instance cannot share a WebView2 profile.
	profile := "WebView2"
	if platform.IsAdmin() {
		profile = "WebView2-admin"
	}
	scale := systemDPI()
	width, height := 1180*scale/96, 780*scale/96

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(platform.DataDir(), profile),
		WindowOptions: webview2.WindowOptions{
			Title:  "ComputerCleaner",
			Width:  width,
			Height: height,
			Center: true,
		},
	})
	if w == nil {
		return false
	}
	defer w.Destroy()
	w.SetSize(int(width), int(height), webview2.HintNone)
	w.Navigate(url)
	w.Run()
	return true
}
