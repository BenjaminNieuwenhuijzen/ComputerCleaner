// Package server exposes the cleaner to the app's own window over a
// loopback-only HTTP API and serves the embedded user interface.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/junk"
	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/scan"
)

//go:embed web
var webFS embed.FS

const (
	largeLimit = 300
	dupesLimit = 200
)

// Server holds the app state shared by all requests.
type Server struct {
	version   string
	token     string
	cats      []junk.Category
	protected []string
	quit      func()
	started   time.Time

	mu        sync.Mutex
	addr      string
	jobs      map[string]*job
	files     map[string]scan.File // files offered to the UI, by id
	kindFiles map[string][]string  // ids handed out per scan kind
	nextID    int64
	clients   int
	everSeen  bool
	lastSeen  time.Time
}

type job struct {
	kind   string
	cancel context.CancelFunc
	prog   scan.Progress

	mu     sync.Mutex
	state  string // running, done, cancelled, error
	errMsg string
	result any
}

// New creates a server. quit is called when the app should exit.
func New(version string, quit func()) *Server {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return &Server{
		version:   version,
		token:     hex.EncodeToString(buf),
		cats:      junk.Categories(platform.JunkRoots()),
		protected: platform.ProtectedDirs(),
		quit:      quit,
		started:   time.Now(),
		jobs:      map[string]*job{},
		files:     map[string]scan.File{},
		kindFiles: map[string][]string{},
	}
}

// SetAddr records the address the server listens on; requests for any other
// host are refused.
func (s *Server) SetAddr(addr string) {
	s.mu.Lock()
	s.addr = addr
	s.mu.Unlock()
}

// Handler returns the HTTP handler for the UI and the API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(static))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path != "/" {
			files.ServeHTTP(w, r)
			return
		}
		page, err := webFS.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
		_, _ = w.Write([]byte(strings.ReplaceAll(string(page), "__TOKEN__", s.token)))
	})

	api := func(method, path string, h http.HandlerFunc) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			tok := r.Header.Get("X-Token")
			if tok == "" {
				tok = r.URL.Query().Get("t")
			}
			if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
				writeError(w, http.StatusUnauthorized, "Geen toegang.")
				return
			}
			if r.Method != method {
				writeError(w, http.StatusMethodNotAllowed, "Methode niet toegestaan.")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			h(w, r)
		})
	}
	api(http.MethodGet, "/api/info", s.handleInfo)
	api(http.MethodGet, "/api/junk", s.handleJunkList)
	api(http.MethodPost, "/api/junk/scan", s.handleJunkScan)
	api(http.MethodPost, "/api/junk/clean", s.handleJunkClean)
	api(http.MethodPost, "/api/scan", s.handleScanStart)
	api(http.MethodGet, "/api/job", s.handleJob)
	api(http.MethodPost, "/api/job/cancel", s.handleJobCancel)
	api(http.MethodPost, "/api/trash", s.handleTrash)
	api(http.MethodPost, "/api/reveal", s.handleReveal)
	api(http.MethodGet, "/api/dirs", s.handleDirs)
	api(http.MethodPost, "/api/elevate", s.handleElevate)
	api(http.MethodGet, "/api/alive", s.handleAlive)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.trusted(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// trusted rejects requests that did not come from the app's own page. The
// Host check stops DNS-rebinding, the Origin check stops other websites from
// calling the API of a running ComputerCleaner.
func (s *Server) trusted(r *http.Request) bool {
	s.mu.Lock()
	addr := s.addr
	s.mu.Unlock()
	if addr != "" {
		_, port, _ := net.SplitHostPort(addr)
		if r.Host != addr && r.Host != "localhost:"+port {
			return false
		}
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "Ongeldig verzoek.")
		return false
	}
	return true
}

func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	drives := platform.Drives()
	if drives == nil {
		drives = []platform.Drive{}
	}
	folders := platform.UserFolders()
	if folders == nil {
		folders = []platform.Folder{}
	}
	s.mu.Lock()
	pages := s.clients
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		// pages is the number of open UI pages; the build's smoke test uses
		// it to see that the app window really loaded the interface.
		"pages":   pages,
		"version": s.version,
		"windows": runtime.GOOS == "windows",
		"admin":   platform.IsAdmin(),
		"user":    platform.UserName(),
		"home":    platform.Home(),
		"folders": folders,
		"drives":  drives,
	})
}

func (s *Server) category(id string) (junk.Category, bool) {
	for _, c := range s.cats {
		if c.ID == id {
			return c, true
		}
	}
	return junk.Category{}, false
}

func (s *Server) handleJunkList(w http.ResponseWriter, _ *http.Request) {
	cats := s.cats
	if cats == nil {
		cats = []junk.Category{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": cats})
}

func (s *Server) handleJunkScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c, ok := s.category(req.ID)
	if !ok {
		writeError(w, http.StatusNotFound, "Onbekende categorie.")
		return
	}
	writeJSON(w, http.StatusOK, c.Scan(r.Context()))
}

func (s *Server) handleJunkClean(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	results := map[string]junk.Outcome{}
	var freed, skipped int64
	for _, id := range req.IDs {
		c, ok := s.category(id)
		if !ok {
			continue
		}
		// Not tied to the request: a clean-up that has started should
		// finish its category even if the window is closed meanwhile.
		o := c.Clean(context.Background())
		results[id] = o
		freed += o.Freed
		skipped += o.Skipped
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "freed": freed, "skipped": skipped})
}

type fileOut struct {
	ID      string    `json:"id"`
	Path    string    `json:"path"`
	Name    string    `json:"name"`
	Dir     string    `json:"dir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

type groupOut struct {
	Size  int64     `json:"size"`
	Files []fileOut `json:"files"`
}

// register remembers a scanned file and returns what the UI gets to see.
// Later requests refer to files by id only, so the API can never be used to
// remove a file that a scan did not find.
func (s *Server) register(kind string, f scan.File) fileOut {
	s.mu.Lock()
	s.nextID++
	id := strconv.FormatInt(s.nextID, 10)
	s.files[id] = f
	s.kindFiles[kind] = append(s.kindFiles[kind], id)
	s.mu.Unlock()
	return fileOut{ID: id, Path: f.Path, Name: filepath.Base(f.Path), Dir: filepath.Dir(f.Path), Size: f.Size, ModTime: f.ModTime}
}

func (s *Server) handleScanStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind          string `json:"kind"`
		Root          string `json:"root"`
		MinSize       int64  `json:"minSize"`
		OlderThanDays int    `json:"olderThanDays"`
		IncludeHidden bool   `json:"includeHidden"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Kind != "large" && req.Kind != "dupes" {
		writeError(w, http.StatusBadRequest, "Onbekend soort scan.")
		return
	}
	if req.MinSize < 0 || req.OlderThanDays < 0 {
		writeError(w, http.StatusBadRequest, "Ongeldig verzoek.")
		return
	}
	opts := scan.Options{
		Root:          filepath.Clean(req.Root),
		MinSize:       req.MinSize,
		IncludeHidden: req.IncludeHidden,
		Protected:     s.protected,
	}
	switch err := scan.ValidateRoot(opts); {
	case errors.Is(err, scan.ErrProtected):
		writeError(w, http.StatusBadRequest, "Deze map is van Windows of van geïnstalleerde programma's en wordt niet doorzocht.")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "Deze map bestaat niet of is niet bereikbaar.")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	j := &job{kind: req.Kind, cancel: cancel, state: "running"}

	s.mu.Lock()
	// One scan per kind at a time; a new one replaces the old one and its
	// results.
	for _, old := range s.jobs {
		if old.kind == req.Kind {
			old.cancel()
		}
	}
	for _, id := range s.kindFiles[req.Kind] {
		delete(s.files, id)
	}
	s.kindFiles[req.Kind] = nil
	s.nextID++
	jobID := "j" + strconv.FormatInt(s.nextID, 10)
	for id, old := range s.jobs {
		if old.kind == req.Kind {
			delete(s.jobs, id)
		}
	}
	s.jobs[jobID] = j
	s.mu.Unlock()

	go func() {
		defer cancel()
		var result any
		var err error
		if req.Kind == "large" {
			opts.Limit = largeLimit
			opts.OlderThan = time.Duration(req.OlderThanDays) * 24 * time.Hour
			var files []scan.File
			var matched int
			files, matched, err = scan.Largest(ctx, opts, &j.prog)
			if err == nil {
				out := make([]fileOut, 0, len(files))
				for _, f := range files {
					out = append(out, s.register(req.Kind, f))
				}
				result = map[string]any{"files": out, "matched": matched}
			}
		} else {
			opts.Limit = dupesLimit
			var groups []scan.Group
			var found int
			var wasted int64
			groups, found, wasted, err = scan.Duplicates(ctx, opts, &j.prog)
			if err == nil {
				out := make([]groupOut, 0, len(groups))
				for _, g := range groups {
					grp := groupOut{Size: g.Size}
					for _, f := range g.Files {
						grp.Files = append(grp.Files, s.register(req.Kind, f))
					}
					out = append(out, grp)
				}
				result = map[string]any{"groups": out, "found": found, "wasted": wasted}
			}
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		switch {
		case errors.Is(err, context.Canceled):
			j.state = "cancelled"
		case err != nil:
			j.state, j.errMsg = "error", "De scan is mislukt: "+err.Error()
		default:
			j.state, j.result = "done", result
		}
	}()

	writeJSON(w, http.StatusOK, map[string]string{"job": jobID})
}

func (s *Server) job(id string) *job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[id]
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	j := s.job(r.URL.Query().Get("id"))
	if j == nil {
		writeError(w, http.StatusNotFound, "Deze scan bestaat niet meer.")
		return
	}
	j.mu.Lock()
	out := map[string]any{"state": j.state, "progress": j.prog.Snapshot()}
	if j.errMsg != "" {
		out["error"] = j.errMsg
	}
	if j.state == "done" {
		out["result"] = j.result
	}
	j.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if j := s.job(req.ID); j != nil {
		j.cancel()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	type failure struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	removed := []string{}
	failed := []failure{}
	var freed int64
	for _, id := range req.IDs {
		s.mu.Lock()
		f, ok := s.files[id]
		s.mu.Unlock()
		if !ok {
			failed = append(failed, failure{ID: id, Error: "Onbekend bestand; scan opnieuw."})
			continue
		}
		err := platform.Trash(f.Path)
		switch {
		case err == nil:
			freed += f.Size
		case errors.Is(err, fs.ErrNotExist):
			// Already gone: nothing left to do for this row.
		default:
			failed = append(failed, failure{ID: id, Name: filepath.Base(f.Path), Error: err.Error()})
			continue
		}
		s.mu.Lock()
		delete(s.files, id)
		s.mu.Unlock()
		removed = append(removed, id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed, "failed": failed, "freed": freed})
}

func (s *Server) handleReveal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	f, ok := s.files[req.ID]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "Onbekend bestand; scan opnieuw.")
		return
	}
	if err := platform.Reveal(f.Path); err != nil {
		writeError(w, http.StatusInternalServerError, "Verkenner kon niet worden geopend.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type dirOut struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// handleDirs feeds the in-app folder picker. With an empty path it returns
// the starting points: the user's folders and the drives.
func (s *Server) handleDirs(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		dirs := []dirOut{}
		if home := platform.Home(); home != "" {
			dirs = append(dirs, dirOut{Name: "Mijn gebruikersmap", Path: home})
		}
		for _, f := range platform.UserFolders() {
			dirs = append(dirs, dirOut{Name: f.Name, Path: f.Path})
		}
		for _, d := range platform.Drives() {
			name := d.Path
			if d.Label != "" {
				name = d.Label + " (" + strings.TrimRight(d.Path, `\`) + ")"
			}
			dirs = append(dirs, dirOut{Name: name, Path: d.Path})
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": "", "parent": "", "dirs": dirs, "selectable": false})
		return
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		writeError(w, http.StatusBadRequest, "Ongeldig pad.")
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Deze map kan niet worden geopend.")
		return
	}
	dirs := []dirOut{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "$") {
			continue
		}
		if fi, err := e.Info(); err != nil || platform.IsHidden(fi) {
			continue
		}
		dirs = append(dirs, dirOut{Name: e.Name(), Path: filepath.Join(path, e.Name())})
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	parent := filepath.Dir(path)
	if parent == path {
		parent = ""
	}
	selectable := scan.ValidateRoot(scan.Options{Root: path, Protected: s.protected}) == nil
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "parent": parent, "dirs": dirs, "selectable": selectable})
}

func (s *Server) handleElevate(w http.ResponseWriter, _ *http.Request) {
	if err := platform.RelaunchAsAdmin(); err != nil {
		writeError(w, http.StatusInternalServerError, "Opnieuw starten als administrator is niet gelukt of geannuleerd.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	go func() {
		time.Sleep(400 * time.Millisecond)
		s.quit()
	}()
}

// handleAlive is a long-lived event stream. It carries no data; an open
// stream simply tells the server that the app's page is still open.
func (s *Server) handleAlive(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Streaming wordt niet ondersteund.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(": ok\n\n"))
	flusher.Flush()

	s.mu.Lock()
	s.clients++
	s.everSeen = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.clients--
		s.lastSeen = time.Now()
		s.mu.Unlock()
	}()

	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// WaitIdle blocks until the app's page has been closed for longer than
// grace, or until it was never opened at all. It is used when the UI runs in
// a browser tab instead of the app's own window.
func (s *Server) WaitIdle(grace time.Duration) {
	for {
		time.Sleep(time.Second)
		s.mu.Lock()
		idle := s.clients == 0 && ((s.everSeen && time.Since(s.lastSeen) > grace) ||
			(!s.everSeen && time.Since(s.started) > 2*time.Minute))
		s.mu.Unlock()
		if idle {
			return
		}
	}
}

// URL returns the address of the UI.
func (s *Server) URL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return "http://" + s.addr + "/"
}
