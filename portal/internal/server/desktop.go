package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/fsx"
)

// Desktop layout per user: one JSON object of at most 64 KiB in <state_dir>/desktop/<user>.json,
// not interpreted by the portal (demo: memory).

const desktopMax = 64 << 10

var desktopMem = struct {
	sync.Mutex
	m map[string][]byte
}{m: map[string][]byte{}}

func (s *Server) desktopRoutes(mux muxer) {
	mux.HandleFunc("GET /api/desktop", s.authed(s.handleDesktopGet))
	mux.HandleFunc("PUT /api/desktop", s.authed(s.handleDesktopPut))
}

// desktopName is the file name of one account's layout: "u-" plus the hex of the name, so names cannot
// collide; very long names use the SHA-256 instead.
func desktopName(user string) string {
	if user == "" {
		return ""
	}
	if len(user) > 64 {
		sum := sha256.Sum256([]byte(user))
		return "h-" + hex.EncodeToString(sum[:])
	}
	return "u-" + hex.EncodeToString([]byte(user))
}

func (s *Server) desktopDir() string {
	if s.src.Mock() || s.cfg.Server.StateDir == "" {
		return ""
	}
	return filepath.Join(s.cfg.Server.StateDir, "desktop")
}

func (s *Server) desktopFile(user string) string {
	dir, name := s.desktopDir(), desktopName(user)
	if dir == "" || name == "" {
		return ""
	}
	return filepath.Join(dir, name+".json")
}

// migrateDesktop copies a layout stored under the old lossy slug name to the new file; without the
// account list nothing is copied.
func (s *Server) migrateDesktop(ctx context.Context, user, newFile string) {
	dir := s.desktopDir()
	if dir == "" {
		return
	}
	acc, err := s.src.Accounts(ctx)
	if err != nil {
		return
	}
	names := make([]string, 0, len(acc.Users))
	for _, u := range acc.Users {
		names = append(names, u.Name)
	}
	copyOldDesktop(dir, user, names, newFile)
}

// copyOldDesktop copies <dir>/<slug>.json to newFile only when the account is the unique owner of that
// slug; in any doubt nothing is copied, the old file stays.
func copyOldDesktop(dir, user string, accounts []string, newFile string) {
	slug := config.Slug(user)
	if slug != user || slug == "" || strings.ContainsAny(slug, "/\\.") {
		return
	}
	found := false
	for _, n := range accounts {
		if n == user {
			found = true
		} else if config.Slug(n) == slug {
			return // another account shares the old file: nobody gets it
		}
	}
	if !found {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, slug+".json"))
	if err != nil || len(data) == 0 || len(data) > desktopMax || !json.Valid(data) {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err == nil {
		_ = fsx.WriteFileAtomic(newFile, data, 0o600)
	}
}

func (s *Server) handleDesktopGet(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	w.Header().Set("Cache-Control", "no-store")
	var data []byte
	if p := s.desktopFile(sess.User); p != "" {
		var err error
		if data, err = os.ReadFile(p); err != nil && os.IsNotExist(err) {
			s.migrateDesktop(s.actx(r, sess), sess.User, p)
			data, _ = os.ReadFile(p)
		}
	} else {
		desktopMem.Lock()
		data = desktopMem.m[sess.User]
		desktopMem.Unlock()
	}
	if len(data) == 0 || !json.Valid(data) {
		data = []byte("null")
	}
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"desktop": data})
}

func (s *Server) handleDesktopPut(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, desktopMax))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "invalid", "desktop layout too large")
		return
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil || obj == nil {
		writeErr(w, http.StatusBadRequest, "invalid", "desktop layout must be a JSON object")
		return
	}
	if p := s.desktopFile(sess.User); p != "" {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", "cannot store desktop layout")
			return
		}
		if err := fsx.WriteFileAtomic(p, data, 0o600); err != nil {
			s.log.Printf("desktop %s: %v", sess.User, err)
			writeErr(w, http.StatusInternalServerError, "internal", "cannot store desktop layout")
			return
		}
	} else {
		desktopMem.Lock()
		desktopMem.m[sess.User] = data
		desktopMem.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}
