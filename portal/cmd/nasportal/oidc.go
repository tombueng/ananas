package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

// runOIDCSecret creates the secret of a configured OIDC client:
//
//	sudo nasportal oidc-client-secret [--config FILE] [--force] <id>
//
// It writes 32 random bytes (base64url, 43 characters – nothing that needs
// escaping in URLs, forms or environment files) into the client's
// secret_file (root:<helper.allowed_group> 0640) and prints the secret once,
// to be entered in the app. An existing file is replaced only with --force.
func runOIDCSecret(args []string) int {
	fl := flag.NewFlagSet("nasportal oidc-client-secret", flag.ContinueOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	force := fl.Bool("force", false, "replace an existing secret")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: nasportal oidc-client-secret [--config FILE] [--force] <client id>")
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	id := fl.Arg(0)
	var cl *config.OIDCClient
	for i := range cfg.OIDC.Clients {
		if cfg.OIDC.Clients[i].ID == id {
			cl = &cfg.OIDC.Clients[i]
		}
	}
	if cl == nil {
		fmt.Fprintf(os.Stderr, "no [[oidc.clients]] entry with id = %q in %s – add it first\n", id, *cfgPath)
		return 2
	}
	if cl.Public {
		fmt.Fprintf(os.Stderr, "client %q is public (public = true) and has no secret\n", id)
		return 2
	}
	gid := -1
	if g, err := user.LookupGroup(cfg.Helper.AllowedGroup); err == nil {
		gid, _ = strconv.Atoi(g.Gid)
	}
	secret := auth.RandomToken(32)
	err = writeSecretFile(cl.SecretFile, secret, gid, *force)
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = "root"
	}
	if os.Geteuid() == 0 {
		(&audit.Log{Path: cfg.Admin.AuditLog}).Write(model.Actor{User: who, IP: "console"}, "oidc.secret",
			map[string]any{"client": id, "file": cl.SecretFile}, err, "")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "secret for %s written to %s – enter it in the app, then: sudo systemctl restart nasportal\n", id, cl.SecretFile)
	fmt.Println(secret)
	return 0
}

// writeSecretFile writes the secret atomically (temporary file + rename),
// never through a symlink; owner root:gid, mode 0640.
func writeSecretFile(path, secret string, gid int, force bool) error {
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("%s exists and is not a regular file", path)
		}
		if !force {
			return fmt.Errorf("%s exists – use --force to replace the secret (the app then needs the new one)", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if os.Geteuid() == 0 && gid >= 0 && dir != "/etc/nasportal" {
		// the web service must reach the file: directory root:<group> 0750
		if st, err := os.Lstat(dir); err == nil && st.IsDir() {
			_ = os.Lchown(dir, 0, gid)
			_ = os.Chmod(dir, 0o750)
		}
	}
	tmp := path + ".neu"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(secret + "\n")
	if werr == nil && os.Geteuid() == 0 && gid >= 0 {
		werr = f.Chown(0, gid)
	}
	if werr == nil {
		werr = f.Chmod(0o640)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, path)
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}
