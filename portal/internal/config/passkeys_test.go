package config

import (
	"strings"
	"testing"
)

func TestPasskeyRP(t *testing.T) {
	c := Defaults()
	if c.Auth.Passkeys {
		t.Fatal("passkeys must be off by default")
	}
	if _, _, err := c.PasskeyRP(); err == nil {
		t.Fatal("without issuer or rp id there is no relying party")
	}
	c.OIDC.Issuer = "https://nas.example.org:5001"
	id, o, err := c.PasskeyRP()
	if err != nil || id != "nas.example.org" || strings.Join(o, " ") != "https://nas.example.org:5001" {
		t.Fatalf("%q %v %v", id, o, err)
	}
	c.Auth.PasskeyRPID = "home.example.org"
	c.Auth.PasskeyOrigins = []string{"https://nas.home.example.org:5001", "https://nas.home.example.org"}
	id, o, err = c.PasskeyRP()
	if err != nil || id != "home.example.org" || len(o) != 2 {
		t.Fatalf("%q %v %v", id, o, err)
	}
	c.Auth.PasskeyOrigins = []string{"https://evil.example"}
	if _, _, err = c.PasskeyRP(); err == nil {
		t.Fatal("foreign origin accepted")
	}
	c.Auth.PasskeyOrigins = []string{"http://nas.example.org"}
	if _, _, err = c.PasskeyRP(); err == nil {
		t.Fatal("http origin accepted")
	}
	for _, bad := range []string{"192.168.1.52", "[::1]", "Disk_Host", "host:5001", "-x.de"} {
		c2 := Defaults()
		c2.Auth.PasskeyRPID = bad
		if _, _, err := c2.PasskeyRP(); err == nil {
			t.Errorf("%q accepted as relying party ID", bad)
		}
	}
	// derived from the HTTPS listener
	c3 := Defaults()
	c3.Auth.PasskeyRPID = "nas.example.org"
	c3.Server.HTTPS = ":443"
	if _, o, _ := c3.PasskeyRP(); strings.Join(o, " ") != "https://nas.example.org" {
		t.Fatalf("%v", o)
	}
	c3.Server.HTTPS = ":5001"
	if _, o, _ := c3.PasskeyRP(); strings.Join(o, " ") != "https://nas.example.org:5001" {
		t.Fatalf("%v", o)
	}
}

func TestPasskeyValidation(t *testing.T) {
	c := Defaults()
	c.Auth.Passkeys = true
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "auth.passkeys") {
		t.Fatalf("passkeys without relying party: %v", err)
	}
	c.Auth.PasskeyRPID = "nas.example.org"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Auth.PasskeyUserVerification = "sometimes"
	if err := c.Validate(); err == nil {
		t.Fatal("bad user verification accepted")
	}
}
