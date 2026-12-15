// Package scan looks through the user's own files for the largest files and
// for exact duplicates. It only reads; removing files is up to the caller.
package scan

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
)

// Options controls a scan.
type Options struct {
	Root string
	// MinSize skips files smaller than this many bytes.
	MinSize int64
	// OlderThan skips files changed more recently than this (0 = no filter).
	OlderThan time.Duration
	// Limit caps the number of files (Largest) or groups (Duplicates).
	Limit int
	// IncludeHidden also scans hidden items, AppData and tool folders such as
	// .git and node_modules.
	IncludeHidden bool
	// Protected folders are never entered.
	Protected []string
}

// File is a file found by a scan.
type File struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// Group is a set of files with identical contents.
type Group struct {
	Size  int64  `json:"size"`
	Files []File `json:"files"`
}

// Wasted is the space freed by keeping just one file of the group.
func (g Group) Wasted() int64 { return g.Size * int64(len(g.Files)-1) }

// Progress is updated while a scan runs and may be read from other goroutines.
type Progress struct {
	files, bytes, done, total atomic.Int64
	comparing                 atomic.Bool
}

// Snapshot is a point-in-time copy of Progress.
type Snapshot struct {
	// Phase is "scan" while walking folders and "compare" while hashing.
	Phase string `json:"phase"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
	// Done and Total are bytes compared so far in the compare phase.
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

// Snapshot returns the current progress.
func (p *Progress) Snapshot() Snapshot {
	s := Snapshot{Phase: "scan", Files: p.files.Load(), Bytes: p.bytes.Load(), Done: p.done.Load(), Total: p.total.Load()}
	if p.comparing.Load() {
		s.Phase = "compare"
	}
	return s
}

// Errors returned by ValidateRoot.
var (
	ErrNotAbsolute = errors.New("path is not absolute")
	ErrNotDir      = errors.New("not a folder")
	ErrProtected   = errors.New("folder is protected")
)

// Folder names that are never scanned, wherever they are.
var alwaysSkip = []string{"$Recycle.Bin", "System Volume Information", "$WinREAgent", "Recovery", "Config.Msi"}

// Folder names skipped unless IncludeHidden is set.
var toolDirs = []string{"AppData", "node_modules"}

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

func within(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	if strings.EqualFold(path, dir) {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return len(path) > len(dir) && strings.EqualFold(path[:len(dir)], dir)
}

// ValidateRoot checks that a folder may be scanned.
func ValidateRoot(o Options) error {
	if !filepath.IsAbs(o.Root) {
		return ErrNotAbsolute
	}
	fi, err := os.Stat(o.Root)
	if err != nil || !fi.IsDir() {
		return ErrNotDir
	}
	for _, p := range o.Protected {
		if within(o.Root, p) {
			return ErrProtected
		}
	}
	return nil
}

func hasName(list []string, name string) bool {
	for _, n := range list {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func skipDir(path string, d fs.DirEntry, o Options) bool {
	name := d.Name()
	if hasName(alwaysSkip, name) {
		return true
	}
	for _, p := range o.Protected {
		if samePath(path, p) {
			return true
		}
	}
	if o.IncludeHidden {
		return false
	}
	if hasName(toolDirs, name) || strings.HasPrefix(name, ".") {
		return true
	}
	if fi, err := d.Info(); err == nil && platform.IsHidden(fi) {
		return true
	}
	return false
}

// walk calls fn for every regular file under o.Root that passes the filters
// shared by all scans. Unreadable folders are skipped silently.
func walk(ctx context.Context, o Options, p *Progress, fn func(File)) error {
	root := filepath.Clean(o.Root)
	var cutoff time.Time
	if o.OlderThan > 0 {
		cutoff = time.Now().Add(-o.OlderThan)
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != root && skipDir(path, d, o) {
				return fs.SkipDir
			}
			return nil
		}
		// Symlinks, junctions and other special entries are not followed.
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil || platform.SkipFile(fi) {
			return nil
		}
		if !o.IncludeHidden && platform.IsHidden(fi) {
			return nil
		}
		p.files.Add(1)
		p.bytes.Add(fi.Size())
		if fi.Size() < o.MinSize {
			return nil
		}
		if !cutoff.IsZero() && fi.ModTime().After(cutoff) {
			return nil
		}
		fn(File{Path: path, Size: fi.Size(), ModTime: fi.ModTime()})
		return nil
	})
}

// fileHeap is a min-heap on size, used to keep the N largest files.
type fileHeap []File

func (h fileHeap) Len() int           { return len(h) }
func (h fileHeap) Less(i, j int) bool { return h[i].Size < h[j].Size }
func (h fileHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *fileHeap) Push(x any)        { *h = append(*h, x.(File)) }
func (h *fileHeap) Pop() any {
	old := *h
	f := old[len(old)-1]
	*h = old[:len(old)-1]
	return f
}

// Largest returns the biggest files under o.Root, largest first. The second
// result is the number of files that matched before the limit was applied.
func Largest(ctx context.Context, o Options, p *Progress) ([]File, int, error) {
	limit := o.Limit
	if limit <= 0 {
		limit = 200
	}
	h := &fileHeap{}
	matched := 0
	err := walk(ctx, o, p, func(f File) {
		matched++
		if h.Len() < limit {
			heap.Push(h, f)
		} else if f.Size > (*h)[0].Size {
			(*h)[0] = f
			heap.Fix(h, 0)
		}
	})
	if err != nil {
		return nil, 0, err
	}
	files := []File(*h)
	sort.Slice(files, func(i, j int) bool {
		if files[i].Size != files[j].Size {
			return files[i].Size > files[j].Size
		}
		return files[i].Path < files[j].Path
	})
	return files, matched, nil
}

const sampleSize = 64 << 10

// sampleHash hashes the first and last 64 KB of a file. It is a cheap way to
// tell most same-sized files apart without reading them completely.
func sampleHash(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyN(h, f, sampleSize); err != nil {
		return "", err
	}
	if _, err := f.Seek(size-sampleSize, io.SeekStart); err != nil {
		return "", err
	}
	if _, err := io.CopyN(h, f, sampleSize); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fullHash(ctx context.Context, path string, p *Progress) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			p.done.Add(int64(n))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Duplicates finds files with identical contents under o.Root. Groups are
// ordered by the space they waste, largest first. The second result is the
// number of groups found before the limit was applied, the third the space
// wasted by all of them.
func Duplicates(ctx context.Context, o Options, p *Progress) ([]Group, int, int64, error) {
	if o.MinSize < 1 {
		o.MinSize = 1 // empty files are all "identical" and free nothing
	}
	bySize := map[int64][]File{}
	if err := walk(ctx, o, p, func(f File) {
		bySize[f.Size] = append(bySize[f.Size], f)
	}); err != nil {
		return nil, 0, 0, err
	}

	var total int64
	for size, files := range bySize {
		if len(files) < 2 {
			delete(bySize, size)
			continue
		}
		total += size * int64(len(files))
	}
	p.total.Store(total)
	p.comparing.Store(true)

	var groups []Group
	for size, files := range bySize {
		candidates := [][]File{files}
		if size > 2*sampleSize {
			candidates = candidates[:0]
			bySample := map[string][]File{}
			for _, f := range files {
				if ctx.Err() != nil {
					return nil, 0, 0, ctx.Err()
				}
				s, err := sampleHash(f.Path, size)
				if err != nil {
					p.done.Add(size)
					continue
				}
				bySample[s] = append(bySample[s], f)
			}
			for _, set := range bySample {
				if len(set) < 2 {
					p.done.Add(size * int64(len(set)))
					continue
				}
				candidates = append(candidates, set)
			}
		}
		for _, cand := range candidates {
			byHash := map[string][]File{}
			for _, f := range cand {
				before := p.done.Load()
				sum, err := fullHash(ctx, f.Path, p)
				if ctx.Err() != nil {
					return nil, 0, 0, ctx.Err()
				}
				// Keep the progress total exact when a file was unreadable
				// or changed size since the walk.
				p.done.Store(before + size)
				if err != nil {
					continue
				}
				byHash[sum] = append(byHash[sum], f)
			}
			for _, set := range byHash {
				if len(set) < 2 {
					continue
				}
				sort.Slice(set, func(i, j int) bool { return set[i].Path < set[j].Path })
				groups = append(groups, Group{Size: size, Files: set})
			}
		}
	}

	sort.Slice(groups, func(i, j int) bool {
		if wi, wj := groups[i].Wasted(), groups[j].Wasted(); wi != wj {
			return wi > wj
		}
		return groups[i].Files[0].Path < groups[j].Files[0].Path
	})
	found := len(groups)
	var wasted int64
	for _, g := range groups {
		wasted += g.Wasted()
	}
	if o.Limit > 0 && len(groups) > o.Limit {
		groups = groups[:o.Limit]
	}
	return groups, found, wasted, nil
}
