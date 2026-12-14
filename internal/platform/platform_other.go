//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// This file exists for development and tests only: ComputerCleaner is a
// Windows app. Nothing here touches real system folders. Junk categories are
// only available inside the sandbox folder named by CC_DEV_ROOT, and "the
// Recycle Bin" is a plain folder.

func devRoot() string { return os.Getenv("CC_DEV_ROOT") }

func trashDir() string {
	if r := devRoot(); r != "" {
		return filepath.Join(r, "Trash")
	}
	return filepath.Join(os.TempDir(), "computercleaner-trash")
}

// Drives reports the volume holding the home folder.
func Drives() []Drive {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return nil
	}
	bs := uint64(st.Bsize)
	return []Drive{{Path: "/", Label: "Systeem", Total: uint64(st.Blocks) * bs, Free: uint64(st.Bavail) * bs}}
}

// Home returns the user's home folder (or the sandbox, when set).
func Home() string {
	if r := devRoot(); r != "" {
		return filepath.Join(r, "Home")
	}
	h, _ := os.UserHomeDir()
	return h
}

// UserFolders returns the scan shortcuts that exist under Home.
func UserFolders() []Folder {
	var out []Folder
	for _, n := range []string{"Downloads", "Documenten", "Bureaublad", "Afbeeldingen"} {
		p := filepath.Join(Home(), n)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, Folder{Name: n, Path: p})
		}
	}
	return out
}

// JunkRoots points at the sandbox, or at nothing when no sandbox is set.
func JunkRoots() Roots {
	r := devRoot()
	if r == "" {
		return Roots{}
	}
	return Roots{
		UserTemp:     filepath.Join(r, "Home", "AppData", "Local", "Temp"),
		WindowsDir:   filepath.Join(r, "Windows"),
		LocalAppData: filepath.Join(r, "Home", "AppData", "Local"),
		ProgramData:  filepath.Join(r, "ProgramData"),
	}
}

// ProtectedDirs are folders the file scans never enter.
func ProtectedDirs() []string {
	if r := devRoot(); r != "" {
		return []string{filepath.Join(r, "Windows"), filepath.Join(r, "ProgramData")}
	}
	return []string{"/proc", "/sys", "/dev", "/usr", "/bin", "/sbin", "/lib", "/etc", "/boot"}
}

// DataDir is where the app keeps its own data.
func DataDir() string { return filepath.Join(os.TempDir(), "computercleaner-data") }

// UserName returns the name of the account the app runs as.
func UserName() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

// IsAdmin reports whether the process runs with full rights.
func IsAdmin() bool { return os.Getenv("CC_DEV_ADMIN") == "1" }

// RelaunchAsAdmin is only supported on Windows.
func RelaunchAsAdmin() error { return errors.New("alleen beschikbaar op Windows") }

// SkipFile reports whether the file scans must leave a file alone.
func SkipFile(fs.FileInfo) bool { return false }

// IsHidden reports whether a file or folder is hidden.
func IsHidden(fi fs.FileInfo) bool { return strings.HasPrefix(fi.Name(), ".") }

// Trash moves a file into the stand-in Recycle Bin folder.
func Trash(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("pad is niet absoluut")
	}
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	dir := trashDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), filepath.Base(path)))
	return os.Rename(path, dst)
}

// RecycleBinInfo returns the size and item count of the stand-in bin.
func RecycleBinInfo() (size, items int64, err error) {
	entries, err := os.ReadDir(trashDir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil {
			size += fi.Size()
			items++
		}
	}
	return size, items, nil
}

// EmptyRecycleBin removes everything in the stand-in bin.
func EmptyRecycleBin() error {
	entries, err := os.ReadDir(trashDir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(trashDir(), e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// Reveal is a no-op outside Windows.
func Reveal(string) error { return nil }

// OpenURL opens a URL in the default browser, when one is available.
func OpenURL(url string) error { return exec.Command("xdg-open", url).Start() }

// ErrorDialog prints the message; there is no dialog outside Windows.
func ErrorDialog(title, message string) { fmt.Fprintf(os.Stderr, "%s: %s\n", title, message) }
