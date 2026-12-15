//go:build windows

package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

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

const windowTitle = "ComputerCleaner"

// fitToScreen keeps the window inside small displays.
func fitToScreen(width, height, scale uint) (uint, uint) {
	metrics := user32.NewProc("GetSystemMetrics")
	const smCxScreen, smCyScreen = 0, 1
	sw, _, _ := metrics.Call(smCxScreen)
	sh, _, _ := metrics.Call(smCyScreen)
	if maxW := uint(sw) - 40*scale/96; sw > 400 && width > maxW {
		width = maxW
	}
	// Leave room for the taskbar, as the window is centred on the screen.
	if maxH := uint(sh) - 130*scale/96; sh > 400 && height > maxH {
		height = maxH
	}
	return width, height
}

// closeLeftoverWindow removes the empty window the WebView2 library leaves
// behind when it fails to start the browser part.
func closeLeftoverWindow() {
	class, _ := windows.UTF16PtrFromString("webview")
	title, _ := windows.UTF16PtrFromString(windowTitle)
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)))
	if hwnd != 0 {
		_, _, _ = user32.NewProc("DestroyWindow").Call(hwnd)
	}
}

// browserFallback watches the library's log output. When WebView2 fails
// after the window was created, the library logs the failure and exits the
// process; start a copy of the app that uses the browser instead, so the
// user is not left with an app that silently disappears.
type browserFallback struct{ once sync.Once }

func (f *browserFallback) Write(p []byte) (int, error) {
	if msg := string(p); strings.Contains(msg, "Creating environment failed") || strings.Contains(msg, "Creating controller failed") {
		f.once.Do(func() {
			if exe, err := os.Executable(); err == nil {
				_ = exec.Command(exe, "--browser").Start()
			}
		})
	}
	return len(p), nil
}

// setWindowIcon gives the window, and with it the taskbar button, the app
// icon in the sizes Windows asks for.
func setWindowIcon(hwnd uintptr) {
	const (
		smCxIcon, smCxSmIcon = 11, 49
		wmSetIcon            = 0x0080
		iconSmall, iconBig   = 0, 1
		iconVersion          = 0x00030000
	)
	metrics := user32.NewProc("GetSystemMetrics")
	create := user32.NewProc("CreateIconFromResourceEx")
	send := user32.NewProc("SendMessageW")
	for _, v := range []struct{ metric, kind uintptr }{{smCxSmIcon, iconSmall}, {smCxIcon, iconBig}} {
		size, _, _ := metrics.Call(v.metric)
		img := iconImage(iconFile, int(size))
		if len(img) == 0 {
			continue
		}
		icon, _, _ := create.Call(uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)), 1, iconVersion, size, size, 0)
		if icon != 0 {
			_, _, _ = send.Call(hwnd, wmSetIcon, v.kind, icon)
		}
	}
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
	width, height := fitToScreen(1180*scale/96, 780*scale/96, scale)
	log.SetOutput(&browserFallback{})

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(platform.DataDir(), profile),
		WindowOptions: webview2.WindowOptions{
			Title:  windowTitle,
			Width:  width,
			Height: height,
			Center: true,
		},
	})
	if w == nil {
		closeLeftoverWindow()
		return false
	}
	defer w.Destroy()
	setWindowIcon(uintptr(w.Window()))
	w.SetSize(int(width), int(height), webview2.HintNone)
	w.Navigate(url)
	w.Run()
	return true
}
