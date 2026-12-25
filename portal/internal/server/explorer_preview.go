package server

// Thumbnails of the file explorer (ansicht=klein): read through the file process of the user (same rights
// check), decoded at most exDekoder at a time, small JPEG cached in memory; the ETag follows size and change time.

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/files"
)

const (
	exMiniCache = 8 << 20 // bytes of thumbnails kept in memory
	exMiniEntry = 1 << 20 // a single thumbnail is never bigger
)

var (
	// thumbnail requests in progress or waiting; keeps them from using up all of exSlots
	exMiniWait = make(chan struct{}, 6)
	// pictures decoded at the same time (RAM and one slow core)
	exDecoder = make(chan struct{}, 1)
	exMini    = newMiniCache(exMiniCache)
)

// miniCache: LRU by bytes. A nil entry remembers "no thumbnail possible"
// (unsupported or too large) so the picture is not tried again.
type miniCache struct {
	mu    sync.Mutex
	max   int
	used  int
	lru   *list.List
	index map[string]*list.Element
}

type miniEntry struct {
	key    string
	data   []byte
	failed string // reason when there is no thumbnail
}

func newMiniCache(max int) *miniCache {
	return &miniCache{max: max, lru: list.New(), index: map[string]*list.Element{}}
}

func (c *miniCache) get(key string) (miniEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.index[key]; ok {
		c.lru.MoveToFront(e)
		return *e.Value.(*miniEntry), true
	}
	return miniEntry{}, false
}

func (c *miniCache) put(key string, data []byte, failed string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.index[key]; ok {
		c.used -= len(e.Value.(*miniEntry).data) + 128
		c.lru.Remove(e)
	}
	c.index[key] = c.lru.PushFront(&miniEntry{key: key, data: data, failed: failed})
	c.used += len(data) + 128
	for c.used > c.max && c.lru.Len() > 1 {
		e := c.lru.Back()
		v := e.Value.(*miniEntry)
		c.used -= len(v.data) + 128
		delete(c.index, v.key)
		c.lru.Remove(e)
	}
}

// miniKey: user, share, path, size and change time – a thumbnail of one
// user is never given to another.
func miniKey(user, share, path string, size, at int64) string {
	h := sha256.Sum256([]byte(strings.Join([]string{user, share, path, strconv.FormatInt(size, 10), strconv.FormatInt(at, 10)}, "\x00")))
	return hex.EncodeToString(h[:])
}

// handleExMini answers GET /api/explorer/file?ansicht=klein.
func (s *Server) handleExMini(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	q := r.URL.Query()
	a := files.Job{Op: files.OpRead, Share: q.Get("share"), Path: q.Get("path")}
	if !files.MiniFormat(strings.ToLower(path.Ext(a.Path))) {
		writeErr(w, http.StatusUnsupportedMediaType, "unsupported", "no thumbnail for this file type")
		return
	}
	select {
	case exMiniWait <- struct{}{}:
		defer func() { <-exMiniWait }()
	case <-r.Context().Done():
		return
	case <-time.After(15 * time.Second):
		exBusy(w)
		return
	}
	k, header, ok := s.exStart(w, r, sess, &a, 30*time.Second)
	if !ok {
		return
	}
	defer k.Close()
	key := miniKey(sess.User, a.Share, a.Path, header.Size, header.At)
	etag := `"` + key[:24] + `"`
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=300, must-revalidate")
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	e, ok := exMini.get(key)
	if !ok {
		e = s.exMiniCreate(w, r, k, header, key)
		if e.data == nil && e.failed == "" {
			return // answered
		}
	}
	if e.data == nil {
		h.Del("ETag")
		writeErr(w, http.StatusUnsupportedMediaType, "unsupported", e.failed)
		return
	}
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(e.data)))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(e.data)
	}
}

func exBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	writeErr(w, http.StatusServiceUnavailable, "busy", "too many file operations at once – try again in a moment")
}

// exMiniErzeugen reads and decodes the picture. A zero result means the
// request was already answered.
func (s *Server) exMiniCreate(w http.ResponseWriter, r *http.Request, k *exChannel, header files.Header, key string) miniEntry {
	if header.Size > files.MiniSourceMax {
		e := miniEntry{failed: "picture too large for a thumbnail"}
		exMini.put(key, nil, e.failed)
		return e
	}
	l := &exReader{k: k, size: header.Size}
	l.Seek(0, io.SeekStart)
	data, err := io.ReadAll(io.LimitReader(l, header.Size+1))
	if err != nil || int64(len(data)) != header.Size {
		writeErr(w, http.StatusBadGateway, "internal", "the file process ended unexpectedly")
		return miniEntry{}
	}
	k.Close() // the file process is no longer needed while decoding waits
	select {
	case exDecoder <- struct{}{}:
		defer func() { <-exDecoder }()
	case <-r.Context().Done():
		return miniEntry{}
	case <-time.After(15 * time.Second):
		exBusy(w)
		return miniEntry{}
	}
	klein, err := files.Thumbnail(data)
	data = nil
	if err != nil || len(klein) > exMiniEntry {
		failed := "this picture cannot be shown as a thumbnail"
		if errors.Is(err, files.ErrMiniGross) {
			failed = "picture too large for a thumbnail"
		}
		e := miniEntry{failed: failed}
		exMini.put(key, nil, failed)
		return e
	}
	exMini.put(key, klein, "")
	return miniEntry{data: klein}
}

// GrosseGeraete: two thumbnails may be decoded at the same time (machines with plenty of RAM).
func LargeDevices() { exDecoder = make(chan struct{}, 2) }
