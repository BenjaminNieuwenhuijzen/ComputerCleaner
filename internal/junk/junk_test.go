package junk

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
)

func write(t *testing.T, path string, size int, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func roots(t *testing.T) (platform.Roots, string) {
	root := t.TempDir()
	local := filepath.Join(root, "Home", "AppData", "Local")
	return platform.Roots{
		UserTemp:     filepath.Join(local, "Temp"),
		WindowsDir:   filepath.Join(root, "Windows"),
		LocalAppData: local,
		ProgramData:  filepath.Join(root, "ProgramData"),
	}, root
}

func find(t *testing.T, cats []Category, id string) Category {
	t.Helper()
	for _, c := range cats {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("category %q not found", id)
	return Category{}
}

func TestTempKeepsRecentFiles(t *testing.T) {
	r, _ := roots(t)
	old := filepath.Join(r.UserTemp, "old.tmp")
	oldNested := filepath.Join(r.UserTemp, "setup", "deep", "old.bin")
	fresh := filepath.Join(r.UserTemp, "fresh.tmp")
	freshNested := filepath.Join(r.UserTemp, "running", "lock.tmp")
	write(t, old, 1000, 48*time.Hour)
	write(t, oldNested, 500, 72*time.Hour)
	write(t, fresh, 300, time.Minute)
	write(t, freshNested, 200, time.Minute)

	c := find(t, Categories(r), "temp")
	if u := c.Scan(context.Background()); u.Bytes != 1500 || u.Files != 2 {
		t.Fatalf("scan = %+v, want 1500 bytes in 2 files", u)
	}
	o := c.Clean(context.Background())
	if o.Freed != 1500 || o.Deleted != 2 || o.Skipped != 0 {
		t.Fatalf("clean = %+v", o)
	}
	if exists(old) || exists(filepath.Join(r.UserTemp, "setup")) {
		t.Error("old files or their emptied folder are still there")
	}
	if !exists(fresh) || !exists(freshNested) {
		t.Error("recent files were removed")
	}
	if !exists(r.UserTemp) {
		t.Error("the Temp folder itself was removed")
	}
}

func TestTempFolderMustBeNamedTemp(t *testing.T) {
	r, root := roots(t)
	// What Windows reports when TEMP is not set: the profile folder.
	r.UserTemp = filepath.Join(root, "Home")
	doc := filepath.Join(root, "Home", "Documents", "thesis.docx")
	write(t, doc, 100, 1000*time.Hour)
	write(t, filepath.Join(r.LocalAppData, "Temp", "old.tmp"), 10, 48*time.Hour)

	c := find(t, Categories(r), "temp")
	o := c.Clean(context.Background())
	if !exists(doc) {
		t.Fatal("a document in the profile folder was removed")
	}
	if o.Deleted != 1 {
		t.Fatalf("clean = %+v, want only the real Temp file removed", o)
	}
}

func TestTempUnderTwoNamesIsCountedOnce(t *testing.T) {
	r, root := roots(t)
	write(t, filepath.Join(r.LocalAppData, "Temp", "old.tmp"), 800, 48*time.Hour)
	alias := filepath.Join(root, "Alias", "Temp")
	if err := os.MkdirAll(filepath.Dir(alias), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.LocalAppData, "Temp"), alias); err != nil {
		t.Skip("symlinks not available:", err)
	}
	r.UserTemp = alias

	c := find(t, Categories(r), "temp")
	if u := c.Scan(context.Background()); u.Bytes != 800 || u.Files != 1 {
		t.Fatalf("scan = %+v, want the file counted once", u)
	}
	if o := c.Clean(context.Background()); o.Freed != 800 || o.Deleted != 1 || o.Skipped != 0 {
		t.Fatalf("clean = %+v", o)
	}
}

func TestBrowserCacheLeavesProfileData(t *testing.T) {
	r, _ := roots(t)
	chrome := filepath.Join(r.LocalAppData, "Google", "Chrome", "User Data")
	cache := filepath.Join(chrome, "Default", "Cache", "Cache_Data", "f_0001")
	cache2 := filepath.Join(chrome, "Profile 2", "Code Cache", "js", "abc")
	ff := filepath.Join(r.LocalAppData, "Mozilla", "Firefox", "Profiles", "x.default", "cache2", "entries", "E1")
	logins := filepath.Join(chrome, "Default", "Login Data")
	history := filepath.Join(chrome, "Default", "History")
	write(t, cache, 4000, time.Minute)
	write(t, cache2, 2000, time.Minute)
	write(t, ff, 1000, time.Minute)
	write(t, logins, 50, time.Hour)
	write(t, history, 50, time.Hour)

	c := find(t, Categories(r), "browser")
	if u := c.Scan(context.Background()); u.Bytes != 7000 || u.Files != 3 {
		t.Fatalf("scan = %+v", u)
	}
	if o := c.Clean(context.Background()); o.Freed != 7000 || o.Deleted != 3 {
		t.Fatalf("clean = %+v", o)
	}
	if exists(cache) || exists(cache2) || exists(ff) {
		t.Error("cache files remain")
	}
	if !exists(logins) || !exists(history) {
		t.Error("passwords or history were removed")
	}
}

func TestCleanDoesNotFollowLinks(t *testing.T) {
	r, root := roots(t)
	outside := filepath.Join(root, "Home", "Documents", "keep.txt")
	write(t, outside, 10, 100*time.Hour)
	if err := os.MkdirAll(r.UserTemp, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(r.UserTemp, "link")
	if err := os.Symlink(filepath.Dir(outside), link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(link, old, old)

	find(t, Categories(r), "temp").Clean(context.Background())
	if !exists(outside) {
		t.Fatal("a file behind a link was removed")
	}
}

func TestCrashDumpsIncludeSingleFile(t *testing.T) {
	r, _ := roots(t)
	dump := filepath.Join(r.WindowsDir, "MEMORY.DMP")
	mini := filepath.Join(r.WindowsDir, "Minidump", "a.dmp")
	other := filepath.Join(r.WindowsDir, "System32", "kernel.dll")
	write(t, dump, 900, time.Hour)
	write(t, mini, 100, time.Hour)
	write(t, other, 100, time.Hour)

	c := find(t, Categories(r), "crash")
	if o := c.Clean(context.Background()); o.Freed != 1000 || o.Deleted != 2 {
		t.Fatalf("clean = %+v", o)
	}
	if !exists(other) {
		t.Fatal("a Windows system file was removed")
	}
}

func TestRecycleBinCategory(t *testing.T) {
	r, _ := roots(t)
	emptied := false
	binInfo = func() (int64, int64, error) { return 1234, 5, nil }
	binEmpty = func() error { emptied = true; return nil }
	t.Cleanup(func() { binInfo, binEmpty = platform.RecycleBinInfo, platform.EmptyRecycleBin })

	c := find(t, Categories(r), "recyclebin")
	if c.Default {
		t.Error("emptying the Recycle Bin must not be ticked by default")
	}
	if u := c.Scan(context.Background()); u.Bytes != 1234 || u.Files != 5 {
		t.Fatalf("scan = %+v", u)
	}
	if o := c.Clean(context.Background()); !emptied || o.Freed != 1234 {
		t.Fatalf("clean = %+v, emptied = %v", o, emptied)
	}
}

func TestNoRootsNoCategories(t *testing.T) {
	if cats := Categories(platform.Roots{}); len(cats) != 0 {
		t.Fatalf("got %d categories without any known folder", len(cats))
	}
}

func TestSafeTarget(t *testing.T) {
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	for path, want := range map[string]bool{
		"":                                  false,
		"Temp":                              false,
		filepath.Join("relative", "a", "b"): false,
		root:                                false,
		filepath.Join(root, "tmp"):          false,
		filepath.Join(root, "home", "temp"): true,
	} {
		if got := safeTarget(path); got != want {
			t.Errorf("safeTarget(%q) = %v, want %v", path, got, want)
		}
	}
}
