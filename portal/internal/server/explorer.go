package server

// File explorer API (/api/explorer/…). Each request starts one file process with the identity of the
// logged-in user (root helper, internal/priv/dateien.go); this layer only checks the request, passes it on
// and copies the answer.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/files"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

const (
	exIdle    = 2 * time.Minute // a transfer without progress for this long is ended
	exTextMax = 1 << 20         // text preview: at most the first MiB
)

// at most this many file processes at once (thumbnails, video seeking, uploads)
var exSlots = make(chan struct{}, 16)

func (s *Server) explorerRoutes(mux muxer) {
	mux.HandleFunc("GET /api/explorer/shares", s.authed(s.handleExShares))
	mux.HandleFunc("GET /api/explorer/list", s.authed(s.handleExList))
	mux.HandleFunc("GET /api/explorer/search", s.authed(s.handleExSearch))
	mux.HandleFunc("GET /api/explorer/file", s.authed(s.handleExFile))
	mux.HandleFunc("HEAD /api/explorer/file", s.authed(s.handleExFile))
	mux.HandleFunc("GET /api/explorer/zip", s.authed(s.handleExZip))
	mux.HandleFunc("POST /api/explorer/upload", s.authed(s.handleExUpload))
	mux.HandleFunc("POST /api/explorer/folder", s.authed(s.handleExFolder))
	mux.HandleFunc("POST /api/explorer/rename", s.authed(s.handleExRename))
	mux.HandleFunc("POST /api/explorer/move", s.authed(s.handleExMove))
	mux.HandleFunc("POST /api/explorer/delete", s.authed(s.handleExDelete))
}

type exChannel struct {
	conn *net.UnixConn
	br   *bufio.Reader
	stop func() bool
	once sync.Once
}

// Close may be called more than once.
func (k *exChannel) Close() {
	k.once.Do(func() {
		k.stop()
		k.conn.Close()
		<-exSlots
	})
}

// exStart validates a, starts the file process and reads its first answer.
// When it returns false it has already answered the request.
func (s *Server) exStart(w http.ResponseWriter, r *http.Request, sess auth.Session, a *files.Job, wait time.Duration) (*exChannel, files.Header, bool) {
	if err := a.Check(); err != nil {
		s.writeModelErr(w, err)
		return nil, files.Header{}, false
	}
	db, ok := s.src.(priv.FileBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "the file explorer is not available in this setup")
		return nil, files.Header{}, false
	}
	select {
	case exSlots <- struct{}{}:
	case <-r.Context().Done():
		return nil, files.Header{}, false
	case <-time.After(15 * time.Second):
		writeErr(w, http.StatusServiceUnavailable, "busy", "too many file operations at once – try again in a moment")
		return nil, files.Header{}, false
	}
	conn, err := db.FileOpen(s.actx(r, sess), *a)
	if err != nil {
		<-exSlots
		s.writeModelErr(w, err)
		return nil, files.Header{}, false
	}
	// the browser went away: end the file process too
	k := &exChannel{conn: conn, br: bufio.NewReaderSize(conn, 64<<10),
		stop: context.AfterFunc(r.Context(), func() { conn.Close() })}
	conn.SetReadDeadline(time.Now().Add(wait))
	header, err := files.ReadHeader(k.br)
	if err != nil {
		k.Close()
		writeErr(w, http.StatusBadGateway, "internal", "the file process ended unexpectedly")
		return nil, files.Header{}, false
	}
	if !header.OK {
		k.Close()
		s.writeModelErr(w, header.Err())
		return nil, files.Header{}, false
	}
	return k, header, true
}

// exJSON passes the framed JSON answer through without decoding it.
func (s *Server) exJSON(w http.ResponseWriter, r *http.Request, sess auth.Session, a *files.Job, wait time.Duration) {
	k, _, ok := s.exStart(w, r, sess, a, wait)
	if !ok {
		return
	}
	defer k.Close()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, files.NewFrameReader(k.br)); err != nil {
		panic(http.ErrAbortHandler) // broken answer: the browser must not take it as complete
	}
}

// fetchOK refuses file contents to pages of other sites.
func fetchOK(r *http.Request) bool {
	v := r.Header.Get("Sec-Fetch-Site")
	return v == "" || v == "same-origin" || v == "none"
}

// leerlaufLeser extends the read deadline on every read.
type idleReader struct {
	r        io.Reader
	deadline func(time.Time) error
}

func (l idleReader) Read(p []byte) (int, error) {
	l.deadline(time.Now().Add(exIdle))
	return l.r.Read(p)
}

// leerlaufSchreiber extends the write deadline towards the browser.
type idleWriter struct {
	http.ResponseWriter
	rc *http.ResponseController
}

func (l idleWriter) Write(p []byte) (int, error) {
	l.rc.SetWriteDeadline(time.Now().Add(exIdle))
	return l.ResponseWriter.Write(p)
}

// disposition builds a Content-Disposition header (RFC 6266/2231).
func disposition(art, name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, name)
	if v := mime.FormatMediaType(art, map[string]string{"filename": name}); v != "" {
		return v
	}
	return art
}

// vorschauTypen: what may be shown inline (never HTML or SVG).
var previewKinds = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon",
	".pdf": "application/pdf",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/ogg", ".flac": "audio/flac", ".wav": "audio/wav",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg", ".mov": "video/quicktime",
	".mkv": "video/x-matroska",
}

// begrenzeRange makes the browser get at most max bytes from offset 0 on.
func limitRange(r *http.Request, max int64) {
	rg := r.Header.Get("Range")
	var from int64
	if strings.HasPrefix(rg, "bytes=") && !strings.Contains(rg, ",") {
		a, _, _ := strings.Cut(strings.TrimPrefix(rg, "bytes="), "-")
		if v, err := strconv.ParseInt(a, 10, 64); err == nil && v >= 0 {
			from = v
		}
	}
	r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, from+max-1))
}

func (s *Server) handleExShares(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	a := files.Job{Op: files.OpShares}
	k, _, ok := s.exStart(w, r, sess, &a, 30*time.Second)
	if !ok {
		return
	}
	defer k.Close()
	var list []map[string]any
	if err := json.NewDecoder(io.LimitReader(files.NewFrameReader(k.br), 4<<20)).Decode(&list); err != nil {
		writeErr(w, http.StatusBadGateway, "internal", "the file process ended unexpectedly")
		return
	}
	// older states: btrbk snapshot groups carry the share's name
	groups := map[string]bool{}
	// a tenant account has no time travel (the snapshots are device data)
	if tenant.FromContext(r.Context()).Tenant == "" {
		for _, g := range s.src.Snapshots(r.Context()).Groups {
			if g.Count > 0 {
				groups[strings.ToLower(g.Name)] = true
			}
		}
	}
	for _, f := range list {
		n, _ := f["name"].(string)
		f["zeitreise"] = groups[strings.ToLower(n)]
	}
	if list == nil {
		list = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": list, "users": sess.User})
}

func (s *Server) handleExList(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	q := r.URL.Query()
	s.exJSON(w, r, sess, &files.Job{Op: files.OpList, Share: q.Get("share"), Path: q.Get("path")}, 60*time.Second)
}

func (s *Server) handleExSearch(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	q := r.URL.Query()
	s.exJSON(w, r, sess, &files.Job{Op: files.OpSearch, Share: q.Get("share"), Path: q.Get("path"), Search: q.Get("q")}, 60*time.Second)
}

// exLeser serves the file process to http.ServeContent; asks for data only after the seek to the single range.
type exReader struct {
	k    *exChannel
	size int64
	pos  int64
	rl   io.Reader
}

func (l *exReader) Seek(off int64, whence int) (int64, error) {
	if l.rl != nil {
		return 0, fmt.Errorf("seek after read")
	}
	switch whence {
	case io.SeekStart:
		l.pos = off
	case io.SeekCurrent:
		l.pos += off
	case io.SeekEnd:
		l.pos = l.size + off
	}
	if l.pos < 0 || l.pos > l.size {
		return 0, fmt.Errorf("invalid offset")
	}
	return l.pos, nil
}

func (l *exReader) Read(p []byte) (int, error) {
	if l.rl == nil {
		l.k.conn.SetWriteDeadline(time.Now().Add(exIdle))
		if _, err := fmt.Fprintf(l.k.conn, "{\"from\":%d}\n", l.pos); err != nil {
			return 0, err
		}
		l.rl = idleReader{r: files.NewFrameReader(l.k.br), deadline: l.k.conn.SetReadDeadline}
	}
	return l.rl.Read(p)
}

func (s *Server) handleExFile(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !fetchOK(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	q := r.URL.Query()
	if q.Get("view") == "small" {
		s.handleExMini(w, r, sess)
		return
	}
	a := files.Job{Op: files.OpRead, Share: q.Get("share"), Path: q.Get("path")}
	k, header, ok := s.exStart(w, r, sess, &a, 30*time.Second)
	if !ok {
		return
	}
	defer k.Close()
	name := path.Base(a.Path)
	h := w.Header()
	ctype := previewKinds[strings.ToLower(path.Ext(name))]
	switch mode := q.Get("view"); {
	case mode == "text":
		// as plain text, never interpreted; the preview gets the first MiB
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Disposition", disposition("inline", name))
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		if header.Size > exTextMax {
			limitRange(r, exTextMax)
		}
	case mode == "1" && ctype == "application/pdf":
		// the PDF viewer of the browser, inside a frame of the portal
		h.Set("Content-Type", ctype)
		h.Set("Content-Disposition", disposition("inline", name))
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; frame-ancestors 'self'")
		h.Set("X-Frame-Options", "SAMEORIGIN")
	case mode == "1" && ctype != "":
		h.Set("Content-Type", ctype)
		h.Set("Content-Disposition", disposition("inline", name))
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	default:
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", disposition("attachment", name))
	}
	if strings.Contains(r.Header.Get("Range"), ",") {
		r.Header.Del("Range") // several ranges: the whole file instead
	}
	h.Set("Cache-Control", "private, no-store")
	ww := idleWriter{ResponseWriter: w, rc: http.NewResponseController(w)}
	http.ServeContent(ww, r, "", time.Unix(header.At, 0), &exReader{k: k, size: header.Size})
}

func (s *Server) handleExZip(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !fetchOK(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	q := r.URL.Query()
	a := files.Job{Op: files.OpZip, Share: q.Get("share"), Paths: q["path"]}
	k, _, ok := s.exStart(w, r, sess, &a, 60*time.Second)
	if !ok {
		return
	}
	defer k.Close()
	name := a.Share
	if len(a.Paths) == 1 {
		name = path.Base(a.Paths[0])
	} else if d := path.Dir(a.Paths[0]); d != "." {
		name = path.Base(d)
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", disposition("attachment", name+".zip"))
	w.WriteHeader(http.StatusOK)
	ww := idleWriter{ResponseWriter: w, rc: http.NewResponseController(w)}
	src := idleReader{r: files.NewFrameReader(k.br), deadline: k.conn.SetReadDeadline}
	if _, err := io.CopyBuffer(ww, src, make([]byte, 64<<10)); err != nil {
		panic(http.ErrAbortHandler) // a broken ZIP must not look complete
	}
}

// handleExHochladen: one file per request, the body is the file (no multipart), streamed without buffering.
func (s *Server) handleExUpload(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if r.ContentLength < 0 {
		writeErr(w, http.StatusLengthRequired, "invalid", "Content-Length is required")
		return
	}
	q := r.URL.Query()
	a := files.Job{Op: files.OpWrite, Share: q.Get("share"), Path: q.Get("path"), Name: q.Get("name"),
		Size: r.ContentLength}
	if q.Get("replace") == "1" {
		a.Conflict = "replace"
	}
	k, _, ok := s.exStart(w, r, sess, &a, 60*time.Second)
	if !ok {
		return
	}
	defer k.Close()
	rc := http.NewResponseController(w)
	buf := make([]byte, 64<<10)
	rest := r.ContentLength
	for rest > 0 {
		rc.SetReadDeadline(time.Now().Add(exIdle))
		n, err := r.Body.Read(buf[:min(int64(len(buf)), rest)])
		if n > 0 {
			k.conn.SetWriteDeadline(time.Now().Add(exIdle))
			if _, werr := k.conn.Write(buf[:n]); werr != nil {
				break // the file process gave up: its answer says why
			}
			rest -= int64(n)
		}
		if err != nil && rest > 0 {
			// browser broke off: closing the socket makes the file process remove the partial file
			writeErr(w, http.StatusBadRequest, "invalid", "upload broke off")
			return
		}
	}
	k.conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
	end, err := files.ReadHeader(k.br)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "internal", "the file process ended unexpectedly")
		return
	}
	if !end.OK {
		s.writeModelErr(w, end.Err())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": files.Join(a.Path, a.Name), "size": end.Size})
}

type exFolderReq struct {
	Share string `json:"share"`
	Path  string `json:"path"`
	Name  string `json:"name"`
}

func (s *Server) handleExFolder(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b exFolderReq
	if !readJSON(w, r, &b) {
		return
	}
	s.exJSON(w, r, sess, &files.Job{Op: files.OpFolder, Share: b.Share, Path: b.Path, Name: b.Name}, time.Minute)
}

func (s *Server) handleExRename(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b exFolderReq
	if !readJSON(w, r, &b) {
		return
	}
	s.exJSON(w, r, sess, &files.Job{Op: files.OpRename, Share: b.Share, Path: b.Path, Name: b.Name}, time.Minute)
}

type exMoveReq struct {
	Share       string   `json:"share"`
	Paths       []string `json:"paths"`
	TargetShare string   `json:"target_share"`
	Target      string   `json:"target"`
	Copy        bool     `json:"copy"`
	Conflict    string   `json:"conflict"`
}

func (s *Server) handleExMove(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b exMoveReq
	if !readJSON(w, r, &b) {
		return
	}
	op := files.OpMove
	if b.Copy {
		op = files.OpCopy
	}
	s.exJSON(w, r, sess, &files.Job{Op: op, Share: b.Share, Paths: b.Paths, TargetShare: b.TargetShare,
		Target: b.Target, Conflict: b.Conflict}, 4*time.Hour)
}

type exDeleteReq struct {
	Share     string   `json:"share"`
	Paths     []string `json:"paths"`
	Permanent bool     `json:"permanent"`
}

func (s *Server) handleExDelete(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b exDeleteReq
	if !readJSON(w, r, &b) {
		return
	}
	s.exJSON(w, r, sess, &files.Job{Op: files.OpDelete, Share: b.Share, Paths: b.Paths, Permanent: b.Permanent}, 4*time.Hour)
}
