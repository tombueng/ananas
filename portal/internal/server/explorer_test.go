package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

// newExplorerServer: mock server serving /api/explorer/ through explorerRoutes.
func newExplorerServer(t *testing.T) (*httptest.Server, *Server, *mock.Source, string) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	src := mock.New(cfg)
	dir := t.TempDir()
	// the demo makes folders read-only; give the write bit back for cleanup
	t.Cleanup(func() {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	src.SetFilesRoot(dir)
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	s := New(cfg, src, static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ex := http.NewServeMux()
	s.explorerRoutes(ex)
	exH := s.headers(ex)
	h := s.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/explorer/") {
			exH.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts, s, src, dir
}

func (c *client) raw(method, path string, body io.Reader, hdr map[string]string) (*http.Response, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, body)
	if c.cookie != "" {
		req.Header.Set("Cookie", cookieName+"="+c.cookie)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func q(kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return v.Encode()
}

func TestExplorerAPI(t *testing.T) {
	ts, _, src, dir := newExplorerServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/explorer/shares", "", nil); r.StatusCode != 401 {
		t.Fatalf("without login: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	csrf := map[string]string{csrfHeader: c.csrf}

	// shares
	r, b := c.raw("GET", "/api/explorer/shares", nil, nil)
	var fl struct {
		Shares []map[string]any `json:"shares"`
	}
	json.Unmarshal(b, &fl)
	m := map[string]map[string]any{}
	for _, f := range fl.Shares {
		m[f["name"].(string)] = f
	}
	if r.StatusCode != 200 || m["share"]["recycle_bin"] != true || m["share"]["zeitreise"] != true || m["music"] == nil {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	if os.Geteuid() != 0 && m["surveillance"]["writable"] != false {
		t.Errorf("read-only share: %v", m["surveillance"])
	}

	// listing
	r, b = c.raw("GET", "/api/explorer/list?"+q("share", "share"), nil, nil)
	if r.StatusCode != 200 || !strings.Contains(string(b), `"name":"Willkommen.txt"`) || !json.Valid(b) {
		t.Fatalf("liste %d %s", r.StatusCode, b)
	}
	for _, p := range []string{"../", "/etc", "a/../../x"} {
		if r, _ := c.raw("GET", "/api/explorer/list?"+q("share", "share", "path", p), nil, nil); r.StatusCode != 400 {
			t.Errorf("pfad %q: %d", p, r.StatusCode)
		}
	}
	if r, _ := c.raw("GET", "/api/explorer/list?"+q("share", "share", "path", "Ausbruch nach etc"), nil, nil); r.StatusCode != 403 {
		t.Errorf("link to /etc: %d", r.StatusCode)
	}
	if r, _ := c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Ausbruch nach etc/passwd"), nil, nil); r.StatusCode != 403 {
		t.Errorf("file behind link to /etc: %d", r.StatusCode)
	}
	if r, _ := c.raw("GET", "/api/explorer/list?"+q("share", "gibtsnicht"), nil, nil); r.StatusCode != 404 {
		t.Errorf("unknown share: %d", r.StatusCode)
	}

	// download: attachment, no sniffing
	welcome, _ := os.ReadFile(filepath.Join(dir, "share", "Willkommen.txt"))
	r, b = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Willkommen.txt"), nil, nil)
	if r.StatusCode != 200 || !bytes.Equal(b, welcome) || r.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download %d %v", r.StatusCode, r.Header)
	}
	// HTML and SVG are never shown inline
	for _, p := range []string{"Dokumente/Brief.html", "Dokumente/Logo.svg"} {
		r, _ = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", p, "view", "1"), nil, nil)
		if r.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") {
			t.Errorf("%s inline: %v", p, r.Header)
		}
		r, b = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", p, "view", "text"), nil, nil)
		if r.Header.Get("Content-Type") != "text/plain; charset=utf-8" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") ||
			!strings.Contains(string(b), "<script>") {
			t.Errorf("%s as text: %v", p, r.Header)
		}
	}
	r, _ = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Bilder/Ananas.png", "view", "1"), nil, nil)
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "inline") {
		t.Errorf("image preview %v", r.Header)
	}
	// thumbnail: small JPEG, ETag, 304; no thumbnail for text and broken files
	r, b = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Bilder/Ananas.png", "view", "small"), nil, nil)
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/jpeg" || len(b) < 100 || r.Header.Get("ETag") == "" {
		t.Errorf("thumbnail %d %v", r.StatusCode, r.Header)
	} else if cfg, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || cfg.Width > 256 || cfg.Height > 256 {
		t.Errorf("thumbnail size %v %v", cfg, err)
	} else {
		r2, _ := c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Bilder/Ananas.png", "view", "small"), nil, map[string]string{"If-None-Match": r.Header.Get("ETag")})
		if r2.StatusCode != 304 {
			t.Errorf("thumbnail revalidation: %d", r2.StatusCode)
		}
	}
	for _, p := range []string{"Willkommen.txt", "Dokumente/Anleitung.pdf"} {
		if r, _ := c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", p, "view", "small"), nil, nil); r.StatusCode != 415 {
			t.Errorf("thumbnail of %s: %d", p, r.StatusCode)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "share", "kaputt.jpg"), []byte("kein bild"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, _ := c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "kaputt.jpg", "view", "small"), nil, nil); r.StatusCode != 415 {
		t.Errorf("thumbnail of a broken file: %d", r.StatusCode)
	}
	if r, _ := c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "../x.jpg", "view", "small"), nil, nil); r.StatusCode != 400 {
		t.Errorf("thumbnail outside the share: %d", r.StatusCode)
	}
	r, _ = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Dokumente/Anleitung.pdf", "view", "1"), nil, nil)
	if r.Header.Get("X-Frame-Options") != "SAMEORIGIN" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Errorf("pdf preview %v", r.Header)
	}
	// ranges (video seeking)
	r, b = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Willkommen.txt"), nil, map[string]string{"Range": "bytes=11-20"})
	if r.StatusCode != 206 || string(b) != string(welcome[11:21]) {
		t.Errorf("range %d %q", r.StatusCode, b)
	}
	r, b = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Willkommen.txt"), nil, map[string]string{"Range": "bytes=0-1,5-6"})
	if r.StatusCode != 200 || !bytes.Equal(b, welcome) {
		t.Errorf("multi range %d", r.StatusCode)
	}
	r, _ = c.raw("HEAD", "/api/explorer/file?"+q("share", "share", "path", "Willkommen.txt"), nil, nil)
	if r.StatusCode != 200 || r.ContentLength != int64(len(welcome)) {
		t.Errorf("HEAD %d %d", r.StatusCode, r.ContentLength)
	}
	// text preview: at most 1 MiB
	gross := bytes.Repeat([]byte("Zeile\n"), 400000)
	os.WriteFile(filepath.Join(dir, "share", "gross.log"), gross, 0o644)
	r, b = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "gross.log", "view", "text"), nil, nil)
	if r.StatusCode != 206 || len(b) != exTextMax || !strings.HasSuffix(r.Header.Get("Content-Range"), "/2400000") {
		t.Errorf("text limit %d %d %v", r.StatusCode, len(b), r.Header.Get("Content-Range"))
	}
	// other sites get no file contents
	r, _ = c.raw("GET", "/api/explorer/file?"+q("share", "share", "path", "Willkommen.txt"), nil, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if r.StatusCode != 403 {
		t.Errorf("cross-site download: %d", r.StatusCode)
	}

	// upload: CSRF, conflict, replace, length
	up := "/api/explorer/upload?" + q("share", "share", "path", "Projekte", "name", "neu.txt")
	if r, _ := c.raw("POST", up, strings.NewReader("hallo"), nil); r.StatusCode != 403 {
		t.Errorf("upload without CSRF token: %d", r.StatusCode)
	}
	if r, _ := c.raw("POST", up, strings.NewReader("hallo"), map[string]string{csrfHeader: c.csrf, "Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Errorf("upload from another origin: %d", r.StatusCode)
	}
	if r, b := c.raw("POST", up, strings.NewReader("hallo"), csrf); r.StatusCode != 200 {
		t.Fatalf("upload %d %s", r.StatusCode, b)
	}
	if r, _ := c.raw("POST", up, strings.NewReader("nochmal"), csrf); r.StatusCode != 409 {
		t.Errorf("second upload: %d", r.StatusCode)
	}
	if r, _ := c.raw("POST", up+"&replace=1", strings.NewReader("ersetzt"), csrf); r.StatusCode != 200 {
		t.Errorf("replace: %d", r.StatusCode)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "share", "Projekte", "neu.txt")); string(b) != "ersetzt" {
		t.Errorf("content %q", b)
	}
	if r, _ := c.raw("POST", up+"x", io.MultiReader(strings.NewReader("ohne Länge")), csrf); r.StatusCode != 411 {
		t.Errorf("chunked upload: %d", r.StatusCode)
	}
	if r, _ := c.raw("POST", "/api/explorer/upload?"+q("share", "share", "name", "../x"), strings.NewReader("x"), csrf); r.StatusCode != 400 {
		t.Errorf("bad name: %d", r.StatusCode)
	}
	if os.Geteuid() != 0 {
		if r, _ := c.raw("POST", "/api/explorer/upload?"+q("share", "share", "path", "Nur lesen", "name", "x"), strings.NewReader("x"), csrf); r.StatusCode != 403 {
			t.Errorf("upload into a read-only folder: %d", r.StatusCode)
		}
	}

	// folder, rename, move, copy, delete
	js := func(path, body string) (*http.Response, map[string]any) {
		return c.do("POST", path, body, csrf)
	}
	if r, m := js("/api/explorer/folder", `{"share":"share","path":"","name":"Neu"}`); r.StatusCode != 200 || m["path"] != "Neu" {
		t.Fatalf("mkdir %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/explorer/folder", `{"share":"share","name":"Neu2"}`, nil); r.StatusCode != 403 {
		t.Errorf("mkdir without CSRF: %d", r.StatusCode)
	}
	if r, _ := js("/api/explorer/rename", `{"share":"share","path":"Neu","name":"Umbenannt"}`); r.StatusCode != 200 {
		t.Fatalf("rename %d", r.StatusCode)
	}
	if r, m := js("/api/explorer/move", `{"share":"share","paths":["Notizen.md"],"target":"Umbenannt"}`); r.StatusCode != 200 || m["done"] != float64(1) {
		t.Fatalf("move %d %v", r.StatusCode, m)
	}
	if r, m := js("/api/explorer/move", `{"share":"share","paths":["Umbenannt/Notizen.md"],"target_share":"music","target":"","copy":true}`); r.StatusCode != 200 || m["done"] != float64(1) {
		t.Fatalf("copy %d %v", r.StatusCode, m)
	}
	if _, err := os.Stat(filepath.Join(dir, "music", "Notizen.md")); err != nil {
		t.Fatal("copy to another share")
	}
	if r, m := js("/api/explorer/delete", `{"share":"share","paths":["Umbenannt"]}`); r.StatusCode != 200 || m["done"] != float64(1) {
		t.Fatalf("delete %d %v", r.StatusCode, m)
	}
	if _, err := os.Stat(filepath.Join(dir, "share", "#recycle", "Umbenannt", "Notizen.md")); err != nil {
		t.Fatal("not in the recycle bin")
	}
	if r, m := js("/api/explorer/delete", `{"share":"music","paths":["Notizen.md"]}`); r.StatusCode != 409 {
		t.Errorf("delete without recycle bin must ask: %d %v", r.StatusCode, m)
	}
	if r, _ := js("/api/explorer/delete", `{"share":"music","paths":["Notizen.md"],"permanent":true}`); r.StatusCode != 200 {
		t.Errorf("permanent delete: %d", r.StatusCode)
	}
	if r, _ := js("/api/explorer/delete", `{"share":"share","paths":[""]}`); r.StatusCode != 400 {
		t.Errorf("delete the share itself: %d", r.StatusCode)
	}
	if r, _ := js("/api/explorer/delete", `{"share":"share","paths":["x"],"extra":1}`); r.StatusCode != 400 {
		t.Errorf("unknown field: %d", r.StatusCode)
	}

	// zip of a folder
	r, b = c.raw("GET", "/api/explorer/zip?"+q("share", "share", "path", "Projekte/nasportal"), nil, nil)
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if r.StatusCode != 200 || err != nil || r.Header.Get("Content-Type") != "application/zip" ||
		!strings.Contains(r.Header.Get("Content-Disposition"), "nasportal.zip") || len(zr.File) != 3 {
		t.Fatalf("zip %d %v %v", r.StatusCode, err, r.Header)
	}

	// search
	r, b = c.raw("GET", "/api/explorer/search?"+q("share", "share", "q", "lauf-06"), nil, nil)
	var su struct {
		Hits []map[string]any `json:"hits"`
	}
	json.Unmarshal(b, &su)
	if r.StatusCode != 200 || len(su.Hits) != 5 {
		t.Fatalf("search %d %s", r.StatusCode, b)
	}

	// audit log (demo: in memory), written when the operation ended
	var actions string
	for i := 0; i < 100; i++ {
		e, _ := src.AuditTail(context.Background(), 50)
		actions = ""
		for _, x := range e {
			actions += x.Action + " "
		}
		if strings.Count(actions, "file.delete") >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, a := range []string{"file.write", "file.folder", "file.rename", "file.move", "file.copy", "file.delete"} {
		if !strings.Contains(actions, a) {
			t.Errorf("audit lacks %s: %s", a, actions)
		}
	}
}

// TestExplorerUploadAbbruch: a broken upload leaves nothing behind.
func TestExplorerUploadAbort(t *testing.T) {
	ts, _, _, dir := newExplorerServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	c.raw("GET", "/api/explorer/shares", nil, nil) // creates the demo tree
	pr, pw := io.Pipe()
	go func() {
		pw.Write(bytes.Repeat([]byte("x"), 100000))
		pw.CloseWithError(io.ErrUnexpectedEOF)
	}()
	req, _ := http.NewRequest("POST", ts.URL+"/api/explorer/upload?"+q("share", "share", "name", "halb.bin"), pr)
	req.ContentLength = 1 << 20
	req.Header.Set("Cookie", cookieName+"="+c.cookie)
	req.Header.Set(csrfHeader, c.csrf)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
	for i := 0; i < 100; i++ {
		ents, _ := os.ReadDir(filepath.Join(dir, "share"))
		rest := ""
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), ".nasportal-") || e.Name() == "halb.bin" {
				rest = e.Name()
			}
		}
		if rest == "" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("partial upload left behind")
}
