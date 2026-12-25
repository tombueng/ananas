package server

// Storage assistant 2: disk manager, new volume, disk replacement and reduction. Administrators
// only; plans only read, steps need the typed "<device> <serial>" and are refused while
// [storage_assistant] enabled = false.

import (
	"net/http"
	"strconv"
	"strings"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) storageManagerRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.StorageManagerBackend, bool) {
		b, ok := s.src.(priv.StorageManagerBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the storage assistant is not available in this setup")
		}
		return b, ok
	}
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.StorageManagerBackend)) func(http.ResponseWriter, *http.Request, auth.Session) {
		return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			if b, ok := be(w); ok {
				h(w, r, sess, b)
			}
		}
	}
	query := func(r *http.Request) priv.StorageOpArgs {
		q := r.URL.Query()
		a := priv.StorageOpArgs{Op: q.Get("op"), Device: q.Get("device"), PartType: q.Get("part_type"), Name: q.Get("name"),
			Profile: q.Get("profile"), Label: q.Get("label"), Mount: q.Get("mount"), Remove: q.Get("remove"),
			Encrypt: q.Get("encrypt") == "1" || q.Get("encrypt") == "true"}
		a.SizeMiB, _ = strconv.ParseUint(q.Get("size_mib"), 10, 64)
		a.DevID, _ = strconv.Atoi(q.Get("devid"))
		if v := q.Get("devices"); v != "" {
			a.Devices = strings.Split(v, ",")
		}
		return a
	}
	get := func(path string, f func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error)) {
		mux.HandleFunc("GET /api/storage-assistant/"+path, s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.StorageManagerBackend) {
			out, err := f(b, r, sess, query(r))
			s.result(w, out, err)
		})))
	}
	post := func(path string, f func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error)) {
		mux.HandleFunc("POST /api/storage-assistant/"+path, s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.StorageManagerBackend) {
			var a priv.StorageOpArgs
			if !readJSON(w, r, &a) {
				return
			}
			out, err := f(b, r, sess, a)
			s.result(w, out, err)
		})))
	}
	get("disks", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, _ priv.StorageOpArgs) (any, error) {
		return b.StorageDisks(s.actx(r, sess))
	})
	get("disk-plan", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageDiskPlan(s.actx(r, sess), a)
	})
	get("volume-plan", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageVolumePlan(s.actx(r, sess), a)
	})
	get("replace-plan", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageReplacePlan(s.actx(r, sess), a)
	})
	get("shrink-plan", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageShrinkPlan(s.actx(r, sess), a)
	})
	post("disk-op", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return nil, b.StorageDiskOp(s.actx(r, sess), a)
	})
	post("volume-create", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageVolumeCreate(s.actx(r, sess), a)
	})
	post("replace-prepare", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return nil, b.StorageReplacePrepare(s.actx(r, sess), a)
	})
	post("replace", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageReplace(s.actx(r, sess), a)
	})
	post("shrink", func(b priv.StorageManagerBackend, r *http.Request, sess auth.Session, a priv.StorageOpArgs) (any, error) {
		return b.StorageShrink(s.actx(r, sess), a)
	})
}
