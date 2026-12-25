package server

// Customisation of catalogue apps: POST /api/catalog/{id}/customization starts the adaptation job and
// answers with it. The provider learns about new clients through oidcSync.

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) catalogPostRun(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b struct {
		LocalOff *bool `json:"local_off"`
		Enforce  bool  `json:"enforce"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	be, ok := s.src.(priv.CatalogCustomizationBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "catalogue apps cannot be adapted in this setup")
		return
	}
	var opts []string
	if b.LocalOff != nil {
		if *b.LocalOff {
			opts = append(opts, "lokal-aus")
		} else {
			opts = append(opts, "lokal-an")
		}
	}
	if b.Enforce {
		opts = append(opts, "erzwingen")
	}
	ref, err := be.CatalogPostRun(s.actx(r, sess), r.PathValue("id"), strings.Join(opts, ","))
	if err == nil {
		go s.oidcSyncSoon()
	}
	s.result(w, ref, err)
}

var (
	oidcSyncMu  sync.Mutex
	oidcSyncSig string
)

// oidcSync hands the client list of the root helper to the running provider
// when it changed since the last time.
func (s *Server) oidcSync(ctx context.Context) {
	if s.oidc == nil {
		return
	}
	be, ok := s.src.(priv.OIDCClientBackend)
	if !ok {
		return
	}
	st, err := be.OIDCClients(ctx)
	if err != nil {
		return
	}
	sig := make([]string, 0, len(st.Clients))
	list := make([]config.OIDCClient, len(st.Clients))
	for i, c := range st.Clients {
		list[i] = c.Config()
		u := append([]string{}, c.RedirectURIs...)
		sort.Strings(u)
		sig = append(sig, c.ID+"|"+strings.Join(u, ",")+"|"+boolStr(c.SecretOK))
	}
	sort.Strings(sig)
	key := strings.Join(sig, ";")
	oidcSyncMu.Lock()
	defer oidcSyncMu.Unlock()
	if key == oidcSyncSig {
		return
	}
	oidcSyncSig = key
	for _, x := range s.oidc.SetClients(list) {
		s.log.Printf("oidc: %s", x)
	}
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// oidcSyncSoon follows a running adaptation: the client appears while the job runs.
func (s *Server) oidcSyncSoon() {
	for _, d := range []time.Duration{3, 8, 20, 45, 90, 150} {
		time.Sleep(d * time.Second)
		s.oidcSync(priv.WithActor(context.Background(), model.Actor{User: "portal", IP: "-"}))
	}
}
