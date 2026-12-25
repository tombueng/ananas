package priv

// Web Push (package webpush, docs/admin/pwa.md). The root helper only prepares
// the two secret files; subscriptions and sending belong to the web process:
//
//	push.init   creates the VAPID key (P-256, PEM) and the bearer token of the
//	            Pulse webhook if they do not exist (O_EXCL, mode 0600, owner
//	            [push] owner) and puts them right if they exist. Refused while
//	            [push] enabled = false. Never returns the private key or the token.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"nasportal/internal/model"
	"nasportal/internal/webpush"
)

// PushBackend is implemented by the helper client, the root helper and the demo source.
type PushBackend interface {
	PushInit(ctx context.Context) (model.PushKeyInfo, error)
}

var (
	_ PushBackend = (*Direct)(nil)
	_ PushBackend = Client{}
)

func (d *Direct) PushInit(_ context.Context) (model.PushKeyInfo, error) {
	p := d.cfg.Push
	if !p.Enabled {
		return model.PushKeyInfo{}, model.Errorf(model.KindUnavailable, "push is switched off ([push] enabled = false)")
	}
	uid, gid := -1, -1
	if p.Owner != "" {
		u, err := user.Lookup(p.Owner)
		if err != nil {
			return model.PushKeyInfo{}, model.Errorf(model.KindUnavailable, "push: user %q not found", p.Owner)
		}
		uid, _ = strconv.Atoi(u.Uid)
		gid, _ = strconv.Atoi(u.Gid)
	}
	var info model.PushKeyInfo
	made, err := ensureSecret(p.KeyFile, uid, gid, func() ([]byte, error) {
		k, err := webpush.GenerateKey()
		if err != nil {
			return nil, err
		}
		return webpush.EncodeKey(k)
	})
	if err != nil {
		return info, model.Errorf(model.KindInternal, "push key: %v", err)
	}
	info.Created = made
	made, err = ensureSecret(p.HookTokenFile, uid, gid, func() ([]byte, error) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		return []byte(hex.EncodeToString(b) + "\n"), nil
	})
	if err != nil {
		return info, model.Errorf(model.KindInternal, "push hook token: %v", err)
	}
	info.Created = info.Created || made
	b, err := os.ReadFile(p.KeyFile)
	if err != nil {
		return info, model.Errorf(model.KindInternal, "push key: %v", err)
	}
	k, err := webpush.ParseKey(b)
	if err != nil {
		return info, model.Errorf(model.KindInternal, "push key: %v", err)
	}
	info.PublicKey = webpush.PublicKey(k)
	return info, nil
}

// ensureSecret creates path with content from gen when it does not exist and
// sets mode 0600 and the owner on it in every case.
func ensureSecret(path string, uid, gid int, gen func() ([]byte, error)) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	created := false
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		created = true
		b, merr := gen()
		if merr == nil {
			_, merr = f.Write(b)
		}
		if cerr := f.Close(); merr == nil {
			merr = cerr
		}
		if merr != nil {
			os.Remove(path)
			return false, merr
		}
	case errors.Is(err, os.ErrExist):
	default:
		return false, err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return created, err
	}
	if !st.Mode().IsRegular() {
		return created, errors.New(path + " is not a regular file")
	}
	if st.Mode().Perm() != 0o600 {
		if err := os.Chmod(path, 0o600); err != nil {
			return created, err
		}
	}
	if uid >= 0 {
		if err := os.Lchown(path, uid, gid); err != nil {
			return created, err
		}
	}
	return created, nil
}

func init() {
	adminOps["push.init"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.PushInit(ctx)
	}}
}

func (c Client) PushInit(ctx context.Context) (model.PushKeyInfo, error) {
	return callT[model.PushKeyInfo](c, ctx, "push.init", nil)
}
