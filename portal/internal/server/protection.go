package server

// Protection overview: GET /api/protection (administrators; answer protection.Overview).
// The handler collects what the existing parts report and lets package protection judge
// it; parts missing on this device are left out, not reported as errors.

import (
	"context"
	"net/http"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/protection"
)

func (s *Server) protectionRoutes(mux muxer) {
	mux.HandleFunc("GET /api/protection", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		writeJSON(w, http.StatusOK, protection.Build(s.protectionInputs(s.actx(r, sess))))
	}))
}

func (s *Server) protectionInputs(ctx context.Context) protection.Inputs {
	in := protection.Inputs{Now: time.Now(), ClientRepoDir: s.cfg.ClientBackup.RepoDir}
	for _, i := range s.cfg.Backup.Incoming {
		in.IncomingPaths = append(in.IncomingPaths, i.Path)
	}
	sh := s.src.Shares(ctx)
	in.Shares = &sh
	sn := s.src.Snapshots(ctx)
	in.Snapshots = &sn
	if c, err := s.src.CatalogState(ctx); err == nil && c.Available {
		in.Catalog = &c
	}
	if v := s.src.VMs(ctx); v.Available {
		in.VMs = &v
		if be, ok := s.src.(priv.VMSnapBackend); ok {
			in.VMSnaps = map[string]model.VMSnapshotInfo{}
			for _, vm := range v.VMs {
				if info, err := be.VMSnapshots(ctx, vm.Name); err == nil {
					in.VMSnaps[vm.Name] = info
				}
			}
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if resp, err := s.src.Chronik(cctx, http.MethodGet, "backups", nil, nil); err == nil && resp.Status == http.StatusOK {
		if jobs, err := protection.ParseJobs(resp.Body); err == nil {
			in.Jobs, in.JobsKnown = jobs, true
		}
	}
	if s.hostingOn() {
		if be, ok := s.src.(priv.HostingBackend); ok {
			if ov, err := be.HostingList(ctx); err == nil {
				for _, x := range ov.Sites {
					in.Sites = append(in.Sites, protection.Site{ID: x.ID, Name: x.Name, Dir: x.Folder, Tenant: x.Tenant, Databases: len(x.Databases)})
				}
			}
		}
	}
	if be, ok := s.src.(priv.CloudBackupBackend); ok {
		if o, err := be.CloudBackupOverview(ctx); err == nil {
			in.Cloud = &o
		}
	}
	if be, ok := s.src.(priv.ClientBackupBackend); ok {
		if o, err := be.ClientBackupOverview(ctx, false); err == nil {
			in.Clients = &o
		}
	}
	if be, ok := s.src.(priv.ProtectionBackend); ok {
		if f, err := be.ProtectionFiles(ctx); err == nil {
			in.Files = &f
		}
	}
	return in
}
