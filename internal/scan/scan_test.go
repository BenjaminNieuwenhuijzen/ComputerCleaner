package scan

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, path string, data []byte, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func fill(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }

func names(files []File) []string {
	var out []string
	for _, f := range files {
		out = append(out, filepath.Base(f.Path))
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestLargest(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "big.iso"), fill(1, 5000), time.Hour)
	write(t, filepath.Join(root, "sub", "medium.zip"), fill(2, 3000), 400*24*time.Hour)
	write(t, filepath.Join(root, "sub", "small.txt"), fill(3, 10), time.Hour)
	write(t, filepath.Join(root, "AppData", "Local", "app.db"), fill(4, 9000), time.Hour)
	write(t, filepath.Join(root, ".git", "pack"), fill(5, 8000), time.Hour)
	write(t, filepath.Join(root, "Windows", "pagefile.sys"), fill(6, 7000), time.Hour)
	protected := []string{filepath.Join(root, "Windows")}

	var p Progress
	files, matched, err := Largest(context.Background(), Options{Root: root, MinSize: 1000, Protected: protected}, &p)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(files); !equal(got, []string{"big.iso", "medium.zip"}) || matched != 2 {
		t.Fatalf("got %v (matched %d)", got, matched)
	}
	if s := p.Snapshot(); s.Files != 3 || s.Phase != "scan" {
		t.Fatalf("progress = %+v", s)
	}

	files, _, _ = Largest(context.Background(), Options{Root: root, MinSize: 1000, Protected: protected, IncludeHidden: true}, &Progress{})
	if got := names(files); !equal(got, []string{"app.db", "pack", "big.iso", "medium.zip"}) {
		t.Fatalf("with hidden: got %v", got)
	}

	files, _, _ = Largest(context.Background(), Options{Root: root, MinSize: 1000, OlderThan: 365 * 24 * time.Hour}, &Progress{})
	if got := names(files); !equal(got, []string{"medium.zip"}) {
		t.Fatalf("older than a year: got %v", got)
	}

	files, matched, _ = Largest(context.Background(), Options{Root: root, MinSize: 1, Limit: 1, Protected: protected}, &Progress{})
	if got := names(files); !equal(got, []string{"big.iso"}) || matched != 3 {
		t.Fatalf("limit 1: got %v (matched %d)", got, matched)
	}
}

func TestDuplicates(t *testing.T) {
	root := t.TempDir()
	big := fill(7, 300_000) // larger than both samples together
	almost := append([]byte{}, big...)
	almost[150_000] = 8 // differs only in the middle, which the samples skip
	write(t, filepath.Join(root, "a", "photo.jpg"), big, time.Hour)
	write(t, filepath.Join(root, "b", "photo (1).jpg"), big, 2*time.Hour)
	write(t, filepath.Join(root, "c", "copy.jpg"), big, 3*time.Hour)
	write(t, filepath.Join(root, "c", "almost.jpg"), almost, time.Hour)
	write(t, filepath.Join(root, "notes.txt"), fill(1, 2000), time.Hour)
	write(t, filepath.Join(root, "notes-copy.txt"), fill(1, 2000), time.Hour)
	write(t, filepath.Join(root, "same-size.txt"), fill(2, 2000), time.Hour)
	write(t, filepath.Join(root, "empty1"), nil, time.Hour)
	write(t, filepath.Join(root, "empty2"), nil, time.Hour)
	write(t, filepath.Join(root, "node_modules", "x", "dup1.js"), fill(9, 5000), time.Hour)
	write(t, filepath.Join(root, "node_modules", "y", "dup2.js"), fill(9, 5000), time.Hour)

	var p Progress
	groups, found, wasted, err := Duplicates(context.Background(), Options{Root: root}, &p)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || found != 2 {
		t.Fatalf("got %d groups (found %d): %+v", len(groups), found, groups)
	}
	if got := names(groups[0].Files); !equal(got, []string{"photo.jpg", "photo (1).jpg", "copy.jpg"}) {
		t.Fatalf("largest group = %v", got)
	}
	if got := names(groups[1].Files); !equal(got, []string{"notes-copy.txt", "notes.txt"}) {
		t.Fatalf("second group = %v", got)
	}
	if want := int64(2*300_000 + 2000); wasted != want {
		t.Fatalf("wasted = %d, want %d", wasted, want)
	}
	if s := p.Snapshot(); s.Phase != "compare" || s.Done != s.Total || s.Total == 0 {
		t.Fatalf("progress = %+v", s)
	}

	groups, found, _, _ = Duplicates(context.Background(), Options{Root: root, MinSize: 100_000, Limit: 1}, &Progress{})
	if len(groups) != 1 || found != 1 {
		t.Fatalf("min size: got %d groups", len(groups))
	}
}

func TestCancel(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a"), fill(1, 10), 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Largest(ctx, Options{Root: root}, &Progress{}); err != context.Canceled {
		t.Fatalf("Largest err = %v", err)
	}
	if _, _, _, err := Duplicates(ctx, Options{Root: root}, &Progress{}); err != context.Canceled {
		t.Fatalf("Duplicates err = %v", err)
	}
}

func TestValidateRoot(t *testing.T) {
	root := t.TempDir()
	win := filepath.Join(root, "Windows")
	if err := os.MkdirAll(filepath.Join(win, "System32"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "WindowsApps"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file.txt")
	write(t, file, nil, 0)
	prot := []string{win}

	for path, want := range map[string]error{
		root:                               nil,
		filepath.Join(root, "WindowsApps"): nil, // only shares a prefix
		win:                                ErrProtected,
		filepath.Join(win, "System32"):     ErrProtected,
		filepath.Join(root, "missing"):     ErrNotDir,
		file:                               ErrNotDir,
		"relative":                         ErrNotAbsolute,
	} {
		if err := ValidateRoot(Options{Root: path, Protected: prot}); err != want {
			t.Errorf("ValidateRoot(%q) = %v, want %v", path, err, want)
		}
	}
}
