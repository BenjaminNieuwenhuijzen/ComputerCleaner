// Package junk finds and removes files that are safe to throw away:
// temporary files, browser caches, crash dumps and the like.
package junk

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
)

// Category is one line in the "Snel opruimen" list.
type Category struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Default says whether the category is ticked when the app starts.
	Default bool `json:"default"`
	// NeedsAdmin marks categories that mostly live in folders only an
	// administrator may write to.
	NeedsAdmin bool `json:"needsAdmin"`

	// globs are expanded when scanning or cleaning. A match that is a folder
	// has its contents removed (the folder itself stays); a match that is a
	// file is removed.
	globs []string
	// minAge protects files that may still be in use, e.g. by an installer.
	minAge     time.Duration
	recycleBin bool
}

// Usage is the result of scanning a category.
type Usage struct {
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
}

// Outcome is the result of cleaning a category.
type Outcome struct {
	Freed   int64 `json:"freed"`
	Deleted int64 `json:"deleted"`
	// Skipped counts files that could not be removed, usually because they
	// are in use or need administrator rights.
	Skipped int64  `json:"skipped"`
	Error   string `json:"error,omitempty"`
}

// The Recycle Bin is reached through these so tests can replace them.
var (
	binInfo  = platform.RecycleBinInfo
	binEmpty = platform.EmptyRecycleBin
)

const tempMinAge = 24 * time.Hour

// Categories builds the category list for the given base folders. Categories
// whose base folder is unknown are left out.
func Categories(r platform.Roots) []Category {
	var cats []Category
	join := func(root string, parts ...string) string {
		if root == "" {
			return ""
		}
		return filepath.Join(append([]string{root}, parts...)...)
	}
	add := func(c Category, globs ...string) {
		for _, g := range globs {
			if g != "" {
				c.globs = append(c.globs, g)
			}
		}
		if len(c.globs) > 0 || c.recycleBin {
			cats = append(cats, c)
		}
	}

	// The temp folder comes from an environment variable. If that variable
	// is missing Windows falls back to the profile folder, so only accept a
	// folder that is actually called Temp.
	var temps []string
	for _, t := range []string{r.UserTemp, join(r.LocalAppData, "Temp")} {
		if t == "" {
			continue
		}
		t = filepath.Clean(t)
		base := filepath.Base(t)
		if !strings.EqualFold(base, "temp") && !strings.EqualFold(base, "tmp") {
			continue
		}
		if len(temps) == 0 || !strings.EqualFold(temps[0], t) {
			temps = append(temps, t)
		}
	}
	add(Category{
		ID:          "temp",
		Name:        "Tijdelijke bestanden",
		Description: "Restanten van apps en installaties in je Temp-map, ouder dan 24 uur.",
		Default:     true,
		minAge:      tempMinAge,
	}, temps...)

	add(Category{
		ID:          "wintemp",
		Name:        "Tijdelijke Windows-bestanden",
		Description: "De Temp-map van Windows zelf, ouder dan 24 uur.",
		Default:     true,
		NeedsAdmin:  true,
		minAge:      tempMinAge,
	}, join(r.WindowsDir, "Temp"))

	var browser []string
	for _, userData := range []string{
		join(r.LocalAppData, "Microsoft", "Edge", "User Data"),
		join(r.LocalAppData, "Google", "Chrome", "User Data"),
		join(r.LocalAppData, "BraveSoftware", "Brave-Browser", "User Data"),
	} {
		for _, profile := range []string{"Default", "Profile *"} {
			for _, cache := range []string{"Cache", "Code Cache", "GPUCache"} {
				browser = append(browser, join(userData, profile, cache))
			}
		}
	}
	browser = append(browser, join(r.LocalAppData, "Mozilla", "Firefox", "Profiles", "*", "cache2"))
	add(Category{
		ID:          "browser",
		Name:        "Browsercache",
		Description: "Opgeslagen kopieën van webpagina's in Edge, Chrome, Brave en Firefox. Wachtwoorden, geschiedenis en cookies blijven staan.",
		Default:     true,
	}, browser...)

	add(Category{
		ID:          "crash",
		Name:        "Crashdumps en foutrapporten",
		Description: "Geheugendumps en rapporten die Windows bewaart nadat een app is vastgelopen.",
		Default:     true,
	},
		join(r.LocalAppData, "CrashDumps"),
		join(r.LocalAppData, "Microsoft", "Windows", "WER", "ReportArchive"),
		join(r.LocalAppData, "Microsoft", "Windows", "WER", "ReportQueue"),
		join(r.ProgramData, "Microsoft", "Windows", "WER", "ReportArchive"),
		join(r.ProgramData, "Microsoft", "Windows", "WER", "ReportQueue"),
		join(r.WindowsDir, "Minidump"),
		join(r.WindowsDir, "MEMORY.DMP"),
	)

	add(Category{
		ID:          "wupdate",
		Name:        "Windows Update-downloads",
		Description: "Installatiebestanden van updates die al zijn gedownload. Windows haalt ze opnieuw op als dat nodig is.",
		NeedsAdmin:  true,
	}, join(r.WindowsDir, "SoftwareDistribution", "Download"))

	if r.LocalAppData != "" || r.UserTemp != "" {
		add(Category{
			ID:          "recyclebin",
			Name:        "Prullenbak",
			Description: "Alles wat nu in de Prullenbak staat. Daarna is het niet meer terug te halen.",
			recycleBin:  true,
		})
	}
	return cats
}

// safeTarget is a last line of defence: never clean a relative path, a drive
// root or a top-level folder, whatever the environment says.
func safeTarget(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	rest := filepath.Clean(p)[len(filepath.VolumeName(p)):]
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' })
	return len(parts) >= 2
}

// target is a folder to empty or a single file to remove.
type target struct {
	path string
	info os.FileInfo
}

// targets expands the globs. The same folder can be reachable under two
// names (Windows often puts the short form C:\Users\LONGNA~1 in %TEMP%), so
// matches that point at the same place are only returned once.
func (c Category) targets() []target {
	var out []target
	for _, g := range c.globs {
		matches, err := filepath.Glob(g)
		if err != nil {
			continue
		}
	next:
		for _, m := range matches {
			if !safeTarget(m) {
				continue
			}
			// A configured folder may itself be a link (a Temp folder moved
			// to another drive); links inside it are never followed.
			fi, err := os.Stat(m)
			if err != nil {
				continue
			}
			for _, seen := range out {
				if os.SameFile(seen.info, fi) {
					continue next
				}
			}
			out = append(out, target{path: m, info: fi})
		}
	}
	return out
}

func (c Category) cutoff() time.Time {
	return time.Now().Add(-c.minAge)
}

// Scan measures how much a category would free up.
func (c Category) Scan(ctx context.Context) Usage {
	var u Usage
	if c.recycleBin {
		size, items, err := binInfo()
		if err == nil {
			u.Bytes, u.Files = size, items
		}
		return u
	}
	cutoff := c.cutoff()
	for _, t := range c.targets() {
		if t.info.IsDir() {
			scanDir(ctx, t.path, cutoff, &u)
		} else if t.info.Mode().IsRegular() && !t.info.ModTime().After(cutoff) {
			u.Bytes += t.info.Size()
			u.Files++
		}
	}
	return u
}

func scanDir(ctx context.Context, dir string, cutoff time.Time, u *Usage) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		// IsDir is false for symlinks and junctions, so those are never
		// followed out of the folder being cleaned.
		if e.IsDir() {
			scanDir(ctx, filepath.Join(dir, e.Name()), cutoff, u)
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().After(cutoff) {
			continue
		}
		if fi.Mode().IsRegular() {
			u.Bytes += fi.Size()
		}
		u.Files++
	}
}

// Clean removes the contents of a category. Files that cannot be removed are
// counted and left in place.
func (c Category) Clean(ctx context.Context) Outcome {
	var o Outcome
	if c.recycleBin {
		size, items, _ := binInfo()
		if err := binEmpty(); err != nil {
			o.Error = err.Error()
			return o
		}
		o.Freed, o.Deleted = size, items
		return o
	}
	cutoff := c.cutoff()
	for _, t := range c.targets() {
		if t.info.IsDir() {
			cleanDir(ctx, t.path, cutoff, &o)
		} else if t.info.Mode().IsRegular() && !t.info.ModTime().After(cutoff) {
			removeFile(t.path, t.info.Size(), &o)
		}
	}
	return o
}

func removeFile(path string, size int64, o *Outcome) bool {
	if err := os.Remove(path); err != nil {
		o.Skipped++
		return false
	}
	o.Deleted++
	o.Freed += size
	return true
}

// cleanDir removes everything in dir that is older than cutoff and reports
// whether dir ended up empty.
func cleanDir(ctx context.Context, dir string, cutoff time.Time, o *Outcome) (empty bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	empty = true
	for _, e := range entries {
		if ctx.Err() != nil {
			return false
		}
		p := filepath.Join(dir, e.Name())
		fi, err := e.Info()
		if err != nil {
			empty = false
			continue
		}
		if e.IsDir() {
			before := o.Deleted
			// Only remove a subfolder that is old itself or that we just
			// emptied; a fresh empty folder may belong to a running app.
			if cleanDir(ctx, p, cutoff, o) && (o.Deleted > before || !fi.ModTime().After(cutoff)) {
				if os.Remove(p) == nil {
					continue
				}
			}
			empty = false
			continue
		}
		if fi.ModTime().After(cutoff) {
			empty = false
			continue
		}
		var size int64
		if fi.Mode().IsRegular() {
			size = fi.Size()
		}
		if !removeFile(p, size, o) {
			empty = false
		}
	}
	return empty
}
