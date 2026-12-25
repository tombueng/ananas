package server

// Energy control centre: reading for every session, changes for administrators only
// (audited by the helper, refused there while [power] enabled is false).

import (
	"net/http"
	"strings"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/power"
	"nasportal/internal/priv"
)

func (s *Server) powerRoutes(mux muxer) {
	do := func(path string, f func(r *http.Request, sess auth.Session, be priv.PowerBackend) error, body any) {
		mux.HandleFunc("POST /api/power/"+path, s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			if body != nil && !readJSON(w, r, body) {
				return
			}
			if err := f(r, sess, s.src); err != nil {
				s.writeModelErr(w, err)
				return
			}
			st, err := s.src.PowerStatus(s.actx(r, sess))
			s.result(w, st, err)
		}))
	}
	mux.HandleFunc("GET /api/power", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		st, err := s.src.PowerStatus(r.Context())
		s.result(w, st, err)
	}))
	var prof struct {
		Profile string `json:"profile"`
		Trial   bool   `json:"trial"`
	}
	do("profile", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerApply(s.actx(r, sess), prof.Profile, prof.Trial)
	}, &prof)
	do("profile/confirm", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerConfirm(s.actx(r, sess))
	}, nil)
	do("profile/revert", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerRevert(s.actx(r, sess))
	}, nil)
	do("profile/reset", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerReset(s.actx(r, sess))
	}, nil)
	var cal struct {
		Watts float64 `json:"watts"`
	}
	do("calibrate", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerCalibrate(s.actx(r, sess), cal.Watts)
	}, &cal)
	var wol struct {
		Mode string `json:"mode"`
	}
	do("wol", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerSetWOL(s.actx(r, sess), wol.Mode)
	}, &wol)
	var wake struct {
		Peer      string `json:"peer"`
		MAC       string `json:"mac"`
		Broadcast string `json:"broadcast"`
	}
	do("wake", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		if wake.Peer == "" && strings.TrimSpace(wake.MAC) == "" {
			return model.Errorf(model.KindInvalid, "peer or mac is required")
		}
		return be.PowerWake(s.actx(r, sess), wake.Peer, wake.MAC, wake.Broadcast)
	}, &wake)
	var sl power.SleepNowRequest
	do("sleep", func(r *http.Request, sess auth.Session, be priv.PowerBackend) error {
		return be.PowerSleepNow(s.actx(r, sess), sl)
	}, &sl)

	mux.HandleFunc("POST /api/power/sleep-schedule", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var b struct {
			Mode     string `json:"mode"`
			Calendar string `json:"calendar"`
			Wake     string `json:"wake"`
			Label    string `json:"label"`
			Confirm  bool   `json:"confirm"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if !b.Confirm {
			s.writeModelErr(w, model.Errorf(model.KindInvalid, "a sleep schedule needs an explicit confirmation"))
			return
		}
		sc, err := s.src.PowerSleepSchedule(s.actx(r, sess), b.Mode, b.Calendar, b.Wake, b.Label)
		s.result(w, sc, err)
	}))
}
