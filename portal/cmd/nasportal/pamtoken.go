package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/jwt"
)

// runPamToken checks a portal token handed over as password by pam_exec
// (expose_authtok writes it to stdin, terminated by NUL). Exit 0 only if the
// signature is valid, the token has not expired, it was issued for the given
// audience and its subject is PAM_USER. Prints nothing (PAM log via syslog).
func runPamToken(args []string) int {
	fl := flag.NewFlagSet("pam-token", flag.ContinueOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	aud := fl.String("aud", "cockpit", "expected audience")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	user := os.Getenv("PAM_USER")
	if user == "" {
		return 1
	}
	in, err := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	if err != nil {
		return 1
	}
	if i := bytes.IndexByte(in, 0); i >= 0 {
		in = in[:i]
	}
	tok := strings.TrimSpace(string(in))
	// a normal password is never a JWT: let the next PAM module decide
	if strings.Count(tok, ".") != 2 || len(tok) < 40 {
		return 1
	}
	c, err := config.Load(*cfgPath)
	if err != nil || c.Auth.JWTKey == "" {
		return 1
	}
	k := &jwt.Key{Path: c.Auth.JWTKey}
	key := k.Get()
	if key == nil {
		return 1
	}
	cl, err := jwt.Verify(key, tok, time.Now())
	if err != nil || cl.Aud != *aud || cl.Sub != user || cl.Iss != "nasportal" {
		fmt.Fprintln(os.Stderr, "pam-token: rejected")
		return 1
	}
	return 0
}
