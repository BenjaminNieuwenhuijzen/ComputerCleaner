package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/junk"
	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
)

type client struct {
	t     *testing.T
	base  string
	token string
}

func setup(t *testing.T) (*client, *Server, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CC_DEV_ROOT", root)
	for _, dir := range []string{"Home/Documenten", "Home/AppData/Local/Temp", "Windows/System32"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := New("test", func() {})
	// Never let a test touch real system folders, whatever the platform
	// layer reports on the machine running it.
	local := filepath.Join(root, "Home", "AppData", "Local")
	s.cats = junk.Categories(platform.Roots{
		UserTemp:     filepath.Join(local, "Temp"),
		WindowsDir:   filepath.Join(root, "Windows"),
		LocalAppData: local,
		ProgramData:  filepath.Join(root, "ProgramData"),
	})
	s.protected = []string{filepath.Join(root, "Windows")}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	s.SetAddr(strings.TrimPrefix(ts.URL, "http://"))
	return &client{t: t, base: ts.URL, token: s.token}, s, root
}

func (c *client) do(method, path string, body any, mod func(*http.Request)) (int, map[string]any) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequest(method, c.base+path, &buf)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("X-Token", c.token)
	if mod != nil {
		mod(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c *client) scan(body map[string]any) map[string]any {
	c.t.Helper()
	code, out := c.do("POST", "/api/scan", body, nil)
	if code != 200 {
		c.t.Fatalf("scan: %d %v", code, out)
	}
	job := out["job"].(string)
	for i := 0; i < 200; i++ {
		_, st := c.do("GET", "/api/job?id="+job, nil, nil)
		if st["state"] == "done" {
			return st["result"].(map[string]any)
		}
		if st["state"] != "running" {
			c.t.Fatalf("job ended as %v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatal("scan did not finish")
	return nil
}

func TestAccessControl(t *testing.T) {
	c, _, _ := setup(t)

	if code, _ := c.do("GET", "/api/info", nil, func(r *http.Request) { r.Header.Del("X-Token") }); code != 401 {
		t.Errorf("no token: %d, want 401", code)
	}
	if code, _ := c.do("GET", "/api/info", nil, func(r *http.Request) { r.Header.Set("X-Token", "wrong") }); code != 401 {
		t.Errorf("wrong token: %d, want 401", code)
	}
	if code, _ := c.do("GET", "/api/info", nil, func(r *http.Request) { r.Host = "evil.example:80" }); code != 403 {
		t.Errorf("foreign host: %d, want 403", code)
	}
	if code, _ := c.do("GET", "/", nil, func(r *http.Request) { r.Host = "evil.example:80" }); code != 403 {
		t.Errorf("page via foreign host: %d, want 403", code)
	}
	if code, _ := c.do("POST", "/api/trash", map[string]any{"ids": []string{"1"}}, func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example")
	}); code != 403 {
		t.Errorf("foreign origin: %d, want 403", code)
	}
	if code, _ := c.do("GET", "/api/trash", nil, nil); code != 405 {
		t.Errorf("GET on a POST endpoint: %d, want 405", code)
	}
	if code, out := c.do("GET", "/api/info", nil, nil); code != 200 || out["version"] != "test" {
		t.Errorf("valid request: %d %v", code, out)
	}

	res, err := http.Get(c.base + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var page bytes.Buffer
	_, _ = page.ReadFrom(res.Body)
	if !strings.Contains(page.String(), c.token) || strings.Contains(page.String(), "__TOKEN__") {
		t.Error("the page does not carry the token")
	}
}

func TestLargeScanAndTrash(t *testing.T) {
	c, _, root := setup(t)
	docs := filepath.Join(root, "Home", "Documenten")
	big := filepath.Join(docs, "film.mkv")
	small := filepath.Join(docs, "brief.txt")
	_ = os.WriteFile(big, make([]byte, 5000), 0o644)
	_ = os.WriteFile(small, make([]byte, 10), 0o644)

	result := c.scan(map[string]any{"kind": "large", "root": docs, "minSize": 1000})
	list := result["files"].([]any)
	if len(list) != 1 {
		t.Fatalf("files = %v", list)
	}
	f := list[0].(map[string]any)
	if f["name"] != "film.mkv" || f["dir"] != docs {
		t.Fatalf("file = %v", f)
	}

	// Paths and unknown ids are not accepted: only ids from a scan are.
	code, out := c.do("POST", "/api/trash", map[string]any{"ids": []string{small, "999"}}, nil)
	if code != 200 || len(out["removed"].([]any)) != 0 || len(out["failed"].([]any)) != 2 {
		t.Fatalf("trash by path: %d %v", code, out)
	}
	if _, err := os.Stat(small); err != nil {
		t.Fatal("a file was removed by path")
	}

	code, out = c.do("POST", "/api/trash", map[string]any{"ids": []string{f["id"].(string)}}, nil)
	if code != 200 || len(out["removed"].([]any)) != 1 || out["freed"].(float64) != 5000 {
		t.Fatalf("trash: %d %v", code, out)
	}
	if _, err := os.Stat(big); err == nil {
		t.Fatal("the file is still in place")
	}
	if runtime.GOOS != "windows" {
		if entries, _ := os.ReadDir(filepath.Join(root, "Trash")); len(entries) != 1 {
			t.Fatal("the file did not end up in the bin")
		}
	}
	// The id is spent.
	_, out = c.do("POST", "/api/trash", map[string]any{"ids": []string{f["id"].(string)}}, nil)
	if len(out["failed"].([]any)) != 1 {
		t.Fatalf("second trash: %v", out)
	}
}

func TestDuplicateScan(t *testing.T) {
	c, _, root := setup(t)
	docs := filepath.Join(root, "Home", "Documenten")
	data := bytes.Repeat([]byte("x"), 3000)
	_ = os.WriteFile(filepath.Join(docs, "a.pdf"), data, 0o644)
	_ = os.WriteFile(filepath.Join(docs, "b.pdf"), data, 0o644)
	_ = os.WriteFile(filepath.Join(docs, "c.pdf"), bytes.Repeat([]byte("y"), 3000), 0o644)

	result := c.scan(map[string]any{"kind": "dupes", "root": docs, "minSize": 100})
	groups := result["groups"].([]any)
	if len(groups) != 1 || result["wasted"].(float64) != 3000 {
		t.Fatalf("result = %v", result)
	}
	if n := len(groups[0].(map[string]any)["files"].([]any)); n != 2 {
		t.Fatalf("group has %d files", n)
	}
}

func TestScanRejectsProtectedAndMissingFolders(t *testing.T) {
	c, _, root := setup(t)
	for _, dir := range []string{filepath.Join(root, "Windows"), filepath.Join(root, "Windows", "System32"), filepath.Join(root, "nope"), "relative"} {
		if code, out := c.do("POST", "/api/scan", map[string]any{"kind": "large", "root": dir}, nil); code != 400 {
			t.Errorf("scan of %q: %d %v, want 400", dir, code, out)
		}
	}
	if code, _ := c.do("POST", "/api/scan", map[string]any{"kind": "other", "root": root}, nil); code != 400 {
		t.Errorf("unknown kind: %d, want 400", code)
	}
}

func TestJunkEndpoints(t *testing.T) {
	c, _, root := setup(t)
	old := filepath.Join(root, "Home", "AppData", "Local", "Temp", "old.tmp")
	_ = os.WriteFile(old, make([]byte, 700), 0o644)
	when := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, when, when)

	_, out := c.do("GET", "/api/junk", nil, nil)
	if n := len(out["categories"].([]any)); n < 4 {
		t.Fatalf("only %d categories", n)
	}
	if code, out := c.do("POST", "/api/junk/scan", map[string]any{"id": "temp"}, nil); code != 200 || out["bytes"].(float64) != 700 {
		t.Fatalf("scan: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/api/junk/scan", map[string]any{"id": "nope"}, nil); code != 404 {
		t.Fatalf("unknown category: %d", code)
	}
	code, out := c.do("POST", "/api/junk/clean", map[string]any{"ids": []string{"temp", "nope"}}, nil)
	if code != 200 || out["freed"].(float64) != 700 {
		t.Fatalf("clean: %d %v", code, out)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("the temp file is still there")
	}
}

func TestDirs(t *testing.T) {
	c, _, root := setup(t)
	_ = os.MkdirAll(filepath.Join(root, "Home", ".cache"), 0o755)

	_, out := c.do("GET", "/api/dirs?path=", nil, nil)
	if len(out["dirs"].([]any)) == 0 || out["selectable"] != false {
		t.Fatalf("roots = %v", out)
	}
	_, out = c.do("GET", "/api/dirs?path="+url.QueryEscape(filepath.Join(root, "Home")), nil, nil)
	var got []string
	for _, d := range out["dirs"].([]any) {
		got = append(got, d.(map[string]any)["name"].(string))
	}
	if strings.Join(got, ",") != "AppData,Documenten" || out["selectable"] != true || out["parent"] != root {
		t.Fatalf("listing = %v", out)
	}
	_, out = c.do("GET", "/api/dirs?path="+url.QueryEscape(filepath.Join(root, "Windows")), nil, nil)
	if out["selectable"] != false {
		t.Fatal("a protected folder can be chosen")
	}
	if code, _ := c.do("GET", "/api/dirs?path=relative", nil, nil); code != 400 {
		t.Fatalf("relative path: %d", code)
	}
}
