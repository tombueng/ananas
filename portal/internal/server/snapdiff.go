package server

// Changes between snapshots (internal/snapdiff): administrators only, not on the tenant allow-list;
// nothing here changes a share or a snapshot.
//
//	GET  /api/snapshots?changes=1               the list of snapshots with a short summary per snapshot
//	GET  /api/snapshots/changes?group=…         progress and summaries of one share (all without group)
//	GET  /api/snapshots/changes/{to}?from=&kind=&dir=&q=&offset=&limit=   changed files of one pair
//	POST /api/snapshots/changes/compute {group} start or prioritise the calculation of a share

import (
	"net/http"
	"strconv"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/snapdiff"
)

func (s *Server) snapdiffRoutes(mux muxer) {
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SnapdiffBackend)) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			b, ok := s.src.(priv.SnapdiffBackend)
			if !ok {
				writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the change summary is not available in this setup")
				return
			}
			h(w, r, sess, b)
		})
	}
	mux.HandleFunc("GET /api/snapshots/changes", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SnapdiffBackend) {
		rep, err := b.SnapdiffSummary(s.actx(r, sess), r.URL.Query().Get("group"))
		s.result(w, rep, err)
	}))
	mux.HandleFunc("GET /api/snapshots/changes/{to}", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SnapdiffBackend) {
		q := r.URL.Query()
		off, _ := strconv.Atoi(q.Get("offset"))
		lim, _ := strconv.Atoi(q.Get("limit"))
		page, err := b.SnapdiffDetail(s.actx(r, sess), snapdiff.Query{To: r.PathValue("to"), From: q.Get("from"),
			Kind: q.Get("kind"), Dir: q.Get("dir"), Search: q.Get("q"), Offset: off, Limit: lim})
		s.result(w, page, err)
	}))
	mux.HandleFunc("POST /api/snapshots/changes/compute", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SnapdiffBackend) {
		var body struct {
			Group string `json:"group"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		rep, err := b.SnapdiffCompute(s.actx(r, sess), body.Group)
		s.result(w, rep, err)
	}))
}

// handleSnapshots answers the snapshot list; administrators can add change summaries with ?changes=1.
func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	snaps := s.src.Snapshots(r.Context())
	if r.URL.Query().Get("changes") == "1" && auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) {
		if b, ok := s.src.(priv.SnapdiffBackend); ok && snaps.Available {
			snaps = withChanges(snaps, func(group string) (snapdiff.GroupReport, bool) {
				rep, err := b.SnapdiffSummary(s.actx(r, sess), group)
				if err != nil || len(rep.Groups) != 1 {
					return snapdiff.GroupReport{}, false
				}
				return rep.Groups[0], true
			})
		}
	}
	writeJSON(w, http.StatusOK, snaps)
}

// withChanges copies the list (the source caches it) and adds the short summaries.
func withChanges(in model.Snapshots, report func(group string) (snapdiff.GroupReport, bool)) model.Snapshots {
	out := in
	out.Groups = make([]model.SnapshotGroup, len(in.Groups))
	for i, g := range in.Groups {
		g.Snapshots = append([]model.Snapshot(nil), g.Snapshots...)
		if rep, ok := report(g.Name); ok {
			byTo := map[string]snapdiff.PairStatus{}
			for _, p := range rep.Pairs {
				byTo[p.To] = p
			}
			for j := range g.Snapshots {
				if p, ok := byTo[g.Snapshots[j].Name]; ok {
					g.Snapshots[j].Change = shortChange(p)
				}
			}
			g.Changes = &model.SnapGroupChanges{Total: rep.Total, Computed: rep.Computed, Failed: rep.Failed, Running: rep.Running}
		}
		out.Groups[i] = g
	}
	return out
}

func shortChange(p snapdiff.PairStatus) *model.SnapChange {
	c := &model.SnapChange{State: p.State}
	if p.Summary == nil {
		return c
	}
	m := p.Summary
	c.Created, c.Modified, c.Deleted, c.Renamed, c.MetadataOnly = m.Counts.Created, m.Counts.Modified, m.Counts.Deleted, m.Counts.Renamed, m.Counts.MetadataOnly
	c.Added, c.Removed, c.Flags, c.Partial = m.Bytes.Added, m.Bytes.Removed, m.Flags, m.Partial
	return c
}
