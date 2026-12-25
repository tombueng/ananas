package priv

// Helper operations for passkeys (WebAuthn). All checks happen here, in the
// root helper: it keeps the challenges, verifies origin, RP ID hash,
// signature and counter, and is the only writer of <totp_dir>/passkeys/.
// The web process passes the browser's answers through.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"nasportal/internal/model"
	"nasportal/internal/webauthn"
)

// PasskeyBackend are the privileged passkey operations.
type PasskeyBackend interface {
	PasskeyList(ctx context.Context, user string) (model.PasskeyList, error)
	// PasskeyRegStart checks password when it is not empty (an empty one means
	// the web process saw a fresh login). Without it a stolen session could add
	// its own passkey and sign in without the password later.
	PasskeyRegStart(ctx context.Context, user, password string) (webauthn.CreationOptions, error)
	PasskeyRegFinish(ctx context.Context, user string, r webauthn.RegistrationResponse) (model.Passkey, error)
	PasskeyRename(ctx context.Context, user, id, name string) error
	// PasskeyDelete checks password when it is not empty (an empty one means
	// the web process saw a fresh login).
	PasskeyDelete(ctx context.Context, user, id, password string) error
	// PasskeyLoginStart: user "" = discoverable credentials.
	PasskeyLoginStart(ctx context.Context, user string) (webauthn.RequestOptions, error)
	// PasskeyLoginFinish: expectUser != "" = second factor of that user.
	PasskeyLoginFinish(ctx context.Context, expectUser string, r webauthn.AssertionResponse) (model.PasskeyLogin, error)
}

func init() {
	ops := map[string]opDef{
		"passkey.list": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.PasskeyList(ctx, a.Name) }},
		"passkey.reg_start": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.PasskeyRegStart(ctx, a.Name, a.Password)
		}},
		"passkey.reg_finish": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			if a.PasskeyReg == nil {
				return nil, model.Errorf(model.KindInvalid, "missing passkey")
			}
			return b.PasskeyRegFinish(ctx, a.Name, *a.PasskeyReg)
		}},
		"passkey.rename": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			return none(b.PasskeyRename(ctx, a.Name, a.ID, a.Label))
		}},
		"passkey.delete": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			return none(b.PasskeyDelete(ctx, a.Name, a.ID, a.Password))
		}},
		"passkey.login_start": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.PasskeyLoginStart(ctx, a.Name)
		}},
		"passkey.login_finish": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			if a.PasskeyAssert == nil {
				return nil, model.Errorf(model.KindInvalid, "missing passkey")
			}
			return b.PasskeyLoginFinish(ctx, a.Name, *a.PasskeyAssert)
		}},
	}
	for k, v := range ops {
		adminOps[k] = v
	}
}

// auditPasskey writes the changes and every login step; the browser's data
// (client data, signature) never reaches the log, only user, id and name.
func (s *Server) auditPasskey(ctx context.Context, req request, data any, err error) {
	if s.Audit == nil {
		return
	}
	var a Args
	_ = json.Unmarshal(req.Args, &a)
	actor := actorOf(ctx)
	user := cleanUser(a.Name)
	var action string
	params := map[string]any{}
	switch req.Op {
	case "passkey.reg_finish":
		action = "passkey.add"
		if p, ok := data.(model.Passkey); ok && err == nil {
			params["id"], params["name"] = p.ID, p.Name
		}
	case "passkey.rename":
		action, params["id"], params["name"] = "passkey.rename", a.ID, a.Label
	case "passkey.delete":
		action, params["id"] = "passkey.remove", a.ID
	case "passkey.login_finish":
		action = "login"
		params["factor"] = "passkey"
		if r, ok := data.(model.PasskeyLogin); ok && err == nil {
			user = r.User
			params["uv"], params["passkey"] = r.UV, r.Name
		}
	default:
		return // list and start operations change nothing
	}
	params["user"] = user
	if actor.User == "" {
		actor.User = user
	}
	actor.User = cleanUser(actor.User)
	if aerr := s.Audit.Write(actor, action, params, err, ""); aerr != nil {
		s.logf("audit log: %v", aerr)
	}
}

// ---------------- client ----------------

func (c Client) PasskeyList(ctx context.Context, user string) (model.PasskeyList, error) {
	return callT[model.PasskeyList](c, ctx, "passkey.list", Args{Name: user})
}
func (c Client) PasskeyRegStart(ctx context.Context, user, password string) (webauthn.CreationOptions, error) {
	return callT[webauthn.CreationOptions](c, ctx, "passkey.reg_start", Args{Name: user, Password: password})
}
func (c Client) PasskeyRegFinish(ctx context.Context, user string, r webauthn.RegistrationResponse) (model.Passkey, error) {
	return callT[model.Passkey](c, ctx, "passkey.reg_finish", Args{Name: user, PasskeyReg: &r})
}
func (c Client) PasskeyRename(ctx context.Context, user, id, name string) error {
	return c.call(ctx, "passkey.rename", Args{Name: user, ID: id, Label: name}, nil)
}
func (c Client) PasskeyDelete(ctx context.Context, user, id, password string) error {
	return c.call(ctx, "passkey.delete", Args{Name: user, ID: id, Password: password}, nil)
}
func (c Client) PasskeyLoginStart(ctx context.Context, user string) (webauthn.RequestOptions, error) {
	return callT[webauthn.RequestOptions](c, ctx, "passkey.login_start", Args{Name: user})
}
func (c Client) PasskeyLoginFinish(ctx context.Context, expectUser string, r webauthn.AssertionResponse) (model.PasskeyLogin, error) {
	return callT[model.PasskeyLogin](c, ctx, "passkey.login_finish", Args{Name: expectUser, PasskeyAssert: &r})
}

// ---------------- direct (runs as root) ----------------

// PasskeyDir is the folder of the passkey records inside the TOTP folder.
func PasskeyDir(totpDir string) string {
	if totpDir == "" {
		return ""
	}
	return filepath.Join(totpDir, "passkeys")
}

// passkeyStore is always there (listing and removing work while the feature
// is switched off).
func (d *Direct) passkeyStore() *webauthn.Store {
	d.initPasskeys()
	return d.pkStore
}

func (d *Direct) initPasskeys() {
	d.pkOnce.Do(func() {
		d.pkStore = &webauthn.Store{Dir: PasskeyDir(d.cfg.Auth.TOTPDir)}
		if !d.cfg.Auth.Passkeys {
			return
		}
		id, origins, err := d.cfg.PasskeyRP()
		if err != nil {
			d.pkErr = err
			return
		}
		host, _ := os.Hostname()
		d.pkSvc = webauthn.New(webauthn.Config{RPID: id, RPName: d.cfg.PasskeyName(host), Origins: origins,
			UV: d.cfg.Auth.PasskeyUserVerification}, d.pkStore)
	})
}

func (d *Direct) passkeys() (*webauthn.Service, error) {
	d.initPasskeys()
	if !d.cfg.Auth.Passkeys {
		return nil, model.Errorf(model.KindUnavailable, "passkeys are switched off ([auth] passkeys)")
	}
	if d.pkErr != nil {
		return nil, model.Errorf(model.KindUnavailable, "passkeys: %v", d.pkErr)
	}
	return d.pkSvc, nil
}

func (d *Direct) PasskeyList(_ context.Context, user string) (model.PasskeyList, error) {
	l, err := d.passkeyStore().List(user)
	out := model.PasskeyList{Enabled: d.cfg.Auth.Passkeys, Passkeys: []model.Passkey{}, Max: webauthn.MaxPasskeys,
		UserVerification: d.cfg.Auth.PasskeyUserVerification}
	if out.UserVerification == "" {
		out.UserVerification = "preferred"
	}
	for _, c := range l {
		out.Passkeys = append(out.Passkeys, c.Public())
	}
	return out, err
}

func (d *Direct) PasskeyRegStart(ctx context.Context, user, password string) (webauthn.CreationOptions, error) {
	svc, err := d.passkeys()
	if err != nil {
		return webauthn.CreationOptions{}, err
	}
	if !d.exists("user", user) {
		return webauthn.CreationOptions{}, model.Errorf(model.KindNotFound, "unknown user %q", user)
	}
	if password != "" {
		if acc, err := d.Authenticate(ctx, user, password); err != nil || acc.User != user {
			return webauthn.CreationOptions{}, model.Errorf(model.KindDenied, "wrong password")
		}
	}
	return svc.BeginRegistration(user, "")
}

func (d *Direct) PasskeyRegFinish(_ context.Context, user string, r webauthn.RegistrationResponse) (model.Passkey, error) {
	svc, err := d.passkeys()
	if err != nil {
		return model.Passkey{}, err
	}
	c, err := svc.FinishRegistration(user, r)
	if err != nil {
		return model.Passkey{}, err
	}
	return c.Public(), nil
}

func (d *Direct) PasskeyRename(_ context.Context, user, id, name string) error {
	return d.passkeyStore().Rename(user, id, name)
}

func (d *Direct) PasskeyDelete(ctx context.Context, user, id, password string) error {
	if password != "" {
		acc, err := d.Authenticate(ctx, user, password)
		if err != nil || acc.User != user {
			return model.Errorf(model.KindDenied, "wrong password")
		}
	}
	return d.passkeyStore().Delete(user, id)
}

func (d *Direct) PasskeyLoginStart(_ context.Context, user string) (webauthn.RequestOptions, error) {
	svc, err := d.passkeys()
	if err != nil {
		return webauthn.RequestOptions{}, err
	}
	return svc.BeginLogin(user)
}

func (d *Direct) PasskeyLoginFinish(_ context.Context, expectUser string, r webauthn.AssertionResponse) (model.PasskeyLogin, error) {
	svc, err := d.passkeys()
	if err != nil {
		return model.PasskeyLogin{}, err
	}
	return svc.FinishLogin(expectUser, r)
}
