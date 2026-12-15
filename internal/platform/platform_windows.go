//go:build windows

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
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32                = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperationW   = shell32.NewProc("SHFileOperationW")
	procSHQueryRecycleBinW = shell32.NewProc("SHQueryRecycleBinW")
	procSHEmptyRecycleBinW = shell32.NewProc("SHEmptyRecycleBinW")
)

func knownFolder(id *windows.KNOWNFOLDERID) string {
	p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return ""
	}
	return p
}

// Drives lists the fixed disks with their capacity and free space.
func Drives() []Drive {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, err := windows.UTF16PtrFromString(root)
		if err != nil || windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		var free, total, totalFree uint64
		if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil || total == 0 {
			continue
		}
		var label [windows.MAX_PATH + 1]uint16
		_ = windows.GetVolumeInformation(p, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
		out = append(out, Drive{
			Path:  root,
			Label: windows.UTF16ToString(label[:]),
			Total: total,
			Free:  free,
		})
	}
	return out
}

// Home returns the user's profile folder.
func Home() string {
	if p := knownFolder(windows.FOLDERID_Profile); p != "" {
		return p
	}
	h, _ := os.UserHomeDir()
	return h
}

// UserFolders returns the well-known folders offered as scan shortcuts.
func UserFolders() []Folder {
	candidates := []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{
		{"Downloads", windows.FOLDERID_Downloads},
		{"Documenten", windows.FOLDERID_Documents},
		{"Bureaublad", windows.FOLDERID_Desktop},
		{"Afbeeldingen", windows.FOLDERID_Pictures},
		{"Video's", windows.FOLDERID_Videos},
		{"Muziek", windows.FOLDERID_Music},
	}
	var out []Folder
	for _, c := range candidates {
		if p := knownFolder(c.id); p != "" {
			out = append(out, Folder{Name: c.name, Path: p})
		}
	}
	return out
}

// JunkRoots returns the base folders for the junk categories.
func JunkRoots() Roots {
	win, _ := windows.GetWindowsDirectory()
	return Roots{
		UserTemp:     os.TempDir(),
		WindowsDir:   win,
		LocalAppData: knownFolder(windows.FOLDERID_LocalAppData),
		ProgramData:  knownFolder(windows.FOLDERID_ProgramData),
	}
}

// ProtectedDirs are folders the file scans never enter.
func ProtectedDirs() []string {
	var out []string
	if win, err := windows.GetWindowsDirectory(); err == nil && win != "" {
		out = append(out, win)
	}
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_ProgramFiles,
		windows.FOLDERID_ProgramFilesX86,
		windows.FOLDERID_ProgramData,
	} {
		if p := knownFolder(id); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DataDir is where the app keeps its own (WebView2) data.
func DataDir() string {
	base := knownFolder(windows.FOLDERID_LocalAppData)
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "ComputerCleaner")
}

// UserName returns the name of the account the app runs as.
func UserName() string {
	u, err := user.Current()
	if err != nil {
		return os.Getenv("USERNAME")
	}
	if i := strings.LastIndex(u.Username, `\`); i >= 0 {
		return u.Username[i+1:]
	}
	return u.Username
}

// IsAdmin reports whether the process runs elevated.
func IsAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// RelaunchAsAdmin starts a second, elevated copy of the app (UAC prompt).
// The caller is expected to exit when it returns nil.
func RelaunchAsAdmin() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

func fileAttributes(fi fs.FileInfo) uint32 {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && d != nil {
		return d.FileAttributes
	}
	return 0
}

const (
	attrRecallOnOpen       = 0x00040000
	attrRecallOnDataAccess = 0x00400000
)

// SkipFile reports whether a file must be left alone by the file scans:
// system files (pagefile.sys and friends) and cloud placeholders that would
// be downloaded as soon as they are read (OneDrive "online only" files).
func SkipFile(fi fs.FileInfo) bool {
	const mask = windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_OFFLINE |
		attrRecallOnOpen | attrRecallOnDataAccess
	return fileAttributes(fi)&mask != 0
}

// IsHidden reports whether a file or folder has the hidden attribute.
func IsHidden(fi fs.FileInfo) bool {
	return fileAttributes(fi)&windows.FILE_ATTRIBUTE_HIDDEN != 0
}

// shFileOpStruct mirrors SHFILEOPSTRUCTW (64-bit layout).
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete           = 0x0003
	fofSilent          = 0x0004
	fofNoConfirmation  = 0x0010
	fofAllowUndo       = 0x0040
	fofNoErrorUI       = 0x0400
	fofWantNukeWarning = 0x4000
)

// Trash moves a single file to the Recycle Bin.
func Trash(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("pad is niet absoluut")
	}
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	u, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	// pFrom is a list of paths and needs a second terminating NUL.
	from := append(u, 0)
	op := shFileOpStruct{
		wFunc: foDelete,
		pFrom: &from[0],
		// fofWantNukeWarning makes Windows ask before deleting permanently
		// when a file cannot go to the Recycle Bin (too large, network drive).
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return fmt.Errorf("Windows-foutcode 0x%X", r)
	}
	if op.fAnyOperationsAborted != 0 {
		return errors.New("geannuleerd")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("bestand is niet verplaatst")
	}
	return nil
}

// shQueryRBInfo mirrors SHQUERYRBINFO (64-bit layout).
type shQueryRBInfo struct {
	cbSize      uint32
	i64Size     int64
	i64NumItems int64
}

func queryRecycleBin(root *uint16) (size, items int64, err error) {
	info := shQueryRBInfo{}
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, _ := procSHQueryRecycleBinW.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&info)))
	if uint32(r) != 0 {
		return 0, 0, fmt.Errorf("SHQueryRecycleBin: 0x%X", uint32(r))
	}
	return info.i64Size, info.i64NumItems, nil
}

// RecycleBinInfo returns the total size and item count of the Recycle Bin.
func RecycleBinInfo() (size, items int64, err error) {
	if size, items, err = queryRecycleBin(nil); err == nil {
		return size, items, nil
	}
	// Querying all drives at once fails on some systems; add them up instead.
	found := false
	for _, d := range Drives() {
		p, perr := windows.UTF16PtrFromString(d.Path)
		if perr != nil {
			continue
		}
		if s, n, qerr := queryRecycleBin(p); qerr == nil {
			size += s
			items += n
			found = true
		}
	}
	if !found {
		return 0, 0, err
	}
	return size, items, nil
}

// EmptyRecycleBin permanently removes everything in the Recycle Bin.
func EmptyRecycleBin() error {
	const (
		noConfirmation = 0x1
		noProgressUI   = 0x2
		noSound        = 0x4
		eUnexpected    = 0x8000FFFF // returned when the bin is already empty
	)
	r, _, _ := procSHEmptyRecycleBinW.Call(0, 0, noConfirmation|noProgressUI|noSound)
	if hr := uint32(r); hr != 0 && hr != eUnexpected {
		return fmt.Errorf("SHEmptyRecycleBin: 0x%X", hr)
	}
	return nil
}

// Reveal opens Explorer with the given file selected.
func Reveal(path string) error {
	if strings.ContainsAny(path, `"`) {
		return errors.New("ongeldig pad")
	}
	cmd := exec.Command("explorer.exe")
	// Explorer needs the quotes after "/select,", which Go's own argument
	// quoting would not produce.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return cmd.Start()
}

// OpenURL opens a URL in the default browser.
func OpenURL(url string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// ErrorDialog shows a blocking error message. The app has no console window,
// so this is the only way to report a fatal start-up problem.
func ErrorDialog(title, message string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(message)
	_, _ = windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONERROR)
}
