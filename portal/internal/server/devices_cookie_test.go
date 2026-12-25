package server

import (
	"testing"

	"nasportal/internal/config"
)

func TestCookieSuffix(t *testing.T) {
	s := &Server{cfg: config.Config{}, opt: Options{SecureCookie: true}}
	if got := s.cookieName(); got != "__Host-nasportal_sid" {
		t.Fatal(got)
	}
	s.cfg.Server.CookieSuffix = "remote"
	for _, got := range []string{s.cookieName(), s.appCookieName(), s.deviceCookieName(), s.oldDeviceCookieName()} {
		if got[len(got)-7:] != "_remote" {
			t.Fatal(got)
		}
	}
}
