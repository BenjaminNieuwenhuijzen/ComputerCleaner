//go:build windows

package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestStructLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("layouts are only defined for 64-bit Windows")
	}
	if n := unsafe.Sizeof(shFileOpStruct{}); n != 56 {
		t.Errorf("SHFILEOPSTRUCTW is %d bytes, want 56", n)
	}
	if n := unsafe.Sizeof(shQueryRBInfo{}); n != 24 {
		t.Errorf("SHQUERYRBINFO is %d bytes, want 24", n)
	}
}

func TestSystemLookups(t *testing.T) {
	drives := Drives()
	if len(drives) == 0 {
		t.Fatal("no drives found")
	}
	for _, d := range drives {
		if d.Total == 0 || d.Free > d.Total {
			t.Errorf("drive %+v has impossible sizes", d)
		}
	}
	if Home() == "" || UserName() == "" || DataDir() == "" {
		t.Errorf("home %q, user %q, data dir %q", Home(), UserName(), DataDir())
	}
	if len(UserFolders()) < 3 {
		t.Errorf("user folders = %+v", UserFolders())
	}
	if len(ProtectedDirs()) < 3 {
		t.Errorf("protected dirs = %v", ProtectedDirs())
	}
	r := JunkRoots()
	for name, p := range map[string]string{"temp": r.UserTemp, "windows": r.WindowsDir, "localappdata": r.LocalAppData, "programdata": r.ProgramData} {
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			t.Errorf("%s root %q is not a folder", name, p)
		}
	}
}

func TestTrashMovesFileToRecycleBin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "computercleaner test (ë).txt")
	if err := os.WriteFile(path, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	_, before, err := RecycleBinInfo()
	if err != nil {
		t.Fatal("RecycleBinInfo:", err)
	}
	if err := Trash(path); err != nil {
		t.Fatal("Trash:", err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("the file is still in place")
	}
	if _, after, _ := RecycleBinInfo(); after != before+1 {
		t.Errorf("Recycle Bin went from %d to %d items, want one more", before, after)
	}

	if err := Trash(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Trash of a missing file = %v, want not-exist", err)
	}
	if err := Trash("relative.txt"); err == nil {
		t.Error("Trash accepted a relative path")
	}
}

func TestEmptyRecycleBin(t *testing.T) {
	// Emptying the Recycle Bin cannot be undone, so only do it on a
	// throwaway machine that asks for it.
	if os.Getenv("CC_TEST_EMPTY_BIN") != "1" {
		t.Skip("set CC_TEST_EMPTY_BIN=1 to run")
	}
	path := filepath.Join(t.TempDir(), "bin.txt")
	_ = os.WriteFile(path, make([]byte, 10), 0o644)
	if err := Trash(path); err != nil {
		t.Fatal(err)
	}
	if err := EmptyRecycleBin(); err != nil {
		t.Fatal(err)
	}
	if size, items, err := RecycleBinInfo(); err != nil || size != 0 || items != 0 {
		t.Fatalf("after emptying: %d bytes, %d items, err %v", size, items, err)
	}
	if err := EmptyRecycleBin(); err != nil {
		t.Fatal("emptying an empty bin:", err)
	}
}

func TestFileAttributes(t *testing.T) {
	dir := t.TempDir()
	set := func(name string, attrs uint32) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		ptr, _ := windows.UTF16PtrFromString(p)
		if err := windows.SetFileAttributes(ptr, attrs); err != nil {
			t.Fatal(err)
		}
		return p
	}
	set("plain.txt", windows.FILE_ATTRIBUTE_NORMAL)
	set("hidden.txt", windows.FILE_ATTRIBUTE_HIDDEN)
	set("system.sys", windows.FILE_ATTRIBUTE_SYSTEM)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if got, want := IsHidden(fi), e.Name() == "hidden.txt"; got != want {
			t.Errorf("IsHidden(%s) = %v", e.Name(), got)
		}
		if got, want := SkipFile(fi), e.Name() == "system.sys"; got != want {
			t.Errorf("SkipFile(%s) = %v", e.Name(), got)
		}
	}
}
