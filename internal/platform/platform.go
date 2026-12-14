// Package platform wraps everything that differs per operating system:
// well-known folders, drives, the Recycle Bin and a few shell helpers.
//
// The real implementation lives in platform_windows.go. platform_other.go is a
// sandboxed stand-in so the rest of the app can be developed and tested on
// Linux or macOS without touching real system folders.
package platform

// Drive describes a fixed disk and how full it is.
type Drive struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}

// Folder is a well-known user folder, such as Downloads.
type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Roots are the base folders the junk categories are built from. An empty
// value means "unknown"; categories that need it are simply left out.
type Roots struct {
	UserTemp     string
	WindowsDir   string
	LocalAppData string
	ProgramData  string
}
