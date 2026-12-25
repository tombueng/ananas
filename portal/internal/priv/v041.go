package priv

// Helper operations for two-factor login (all checks happen here; secrets leave the helper
// only once, in the otpauth URI during setup) and the status of incoming backups.

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"nasportal/internal/backup"
	"nasportal/internal/model"
	"nasportal/internal/totp"
)

// OpTOTPVerify is audited as a login step, not as a change.
const OpTOTPVerify = "totp.verify"

// V041Backend are the privileged operations of two-factor login and backup status.
type V041Backend interface {
	TOTPStatus(ctx context.Context, user string) (model.TOTPStatus, error)
	TOTPStart(ctx context.Context, user string) (model.TOTPStart, error)
	TOTPConfirm(ctx context.Context, user, code string) (model.TOTPConfirm, error)
	TOTPDisable(ctx context.Context, user, password, code string) error
	TOTPVerify(ctx context.Context, user, code string) (model.TOTPResult, error)
	BackupStatus(ctx context.Context) (model.Backup, error)
}

func init() {
	ops := map[string]opDef{
		"totp.status": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.TOTPStatus(ctx, a.Name) }},
		"totp.start":  {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.TOTPStart(ctx, a.Name) }},
		"totp.confirm": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.TOTPConfirm(ctx, a.Name, a.Code)
		}},
		"totp.disable": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			return none(b.TOTPDisable(ctx, a.Name, a.Password, a.Code))
		}},
		// audited by auditTOTP as "login"
		OpTOTPVerify:    {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.TOTPVerify(ctx, a.Name, a.Code) }},
		"backup.status": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.BackupStatus(ctx) }},
	}
	for k, v := range ops {
		adminOps[k] = v
	}
}

// auditTOTP writes the second login step: action "login" with the factor.
func (s *Server) auditTOTP(ctx context.Context, raw json.RawMessage, data any, err error) {
	if s.Audit == nil {
		return
	}
	var a Args
	_ = json.Unmarshal(raw, &a)
	factor := "totp"
	if !totp.IsCodeFormat(totp.NormalizeCode(a.Code)) {
		factor = "recovery"
	}
	if r, ok := data.(model.TOTPResult); ok && err == nil {
		factor = r.Factor
	}
	actor := actorOf(ctx)
	user := cleanUser(a.Name)
	if actor.User == "" {
		actor.User = user
	}
	actor.User = cleanUser(actor.User)
	if aerr := s.Audit.Write(actor, "login", map[string]any{"user": user, "factor": factor}, err, ""); aerr != nil {
		s.logf("audit log: %v", aerr)
	}
}

// ---------------- client ----------------

func (c Client) TOTPStatus(ctx context.Context, user string) (model.TOTPStatus, error) {
	return callT[model.TOTPStatus](c, ctx, "totp.status", Args{Name: user})
}
func (c Client) TOTPStart(ctx context.Context, user string) (model.TOTPStart, error) {
	return callT[model.TOTPStart](c, ctx, "totp.start", Args{Name: user})
}
func (c Client) TOTPConfirm(ctx context.Context, user, code string) (model.TOTPConfirm, error) {
	return callT[model.TOTPConfirm](c, ctx, "totp.confirm", Args{Name: user, Code: code})
}
func (c Client) TOTPDisable(ctx context.Context, user, password, code string) error {
	return c.call(ctx, "totp.disable", Args{Name: user, Password: password, Code: code}, nil)
}
func (c Client) TOTPVerify(ctx context.Context, user, code string) (model.TOTPResult, error) {
	return callT[model.TOTPResult](c, ctx, OpTOTPVerify, Args{Name: user, Code: code})
}
func (c Client) BackupStatus(ctx context.Context) (model.Backup, error) {
	return callT[model.Backup](c, ctx, "backup.status", nil)
}

// ---------------- direct (runs as root) ----------------

func (d *Direct) issuer() string {
	if d.cfg.Auth.TOTPIssuer != "" {
		return d.cfg.Auth.TOTPIssuer
	}
	if t := strings.ReplaceAll(d.cfg.UI.Title, ":", " "); t != "" {
		return t
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "nasportal"
}

func (d *Direct) TOTPStatus(_ context.Context, user string) (model.TOTPStatus, error) {
	return d.totp.Status(user)
}
func (d *Direct) TOTPStart(_ context.Context, user string) (model.TOTPStart, error) {
	if !d.exists("user", user) {
		return model.TOTPStart{}, model.Errorf(model.KindNotFound, "unknown user %q", user)
	}
	return d.totp.Start(user, d.issuer())
}
func (d *Direct) TOTPConfirm(_ context.Context, user, code string) (model.TOTPConfirm, error) {
	return d.totp.Confirm(user, code)
}

// TOTPDisable needs the account password and a current code (or a
// recovery code).
func (d *Direct) TOTPDisable(ctx context.Context, user, password, code string) error {
	acc, err := d.Authenticate(ctx, user, password)
	if err != nil || acc.User != user {
		return model.Errorf(model.KindDenied, "wrong password")
	}
	return d.totp.Disable(user, code)
}
func (d *Direct) TOTPVerify(_ context.Context, user, code string) (model.TOTPResult, error) {
	return d.totp.Verify(user, code)
}

func (d *Direct) BackupStatus(ctx context.Context) (model.Backup, error) {
	b := model.Backup{Receive: []model.BackupReceive{}, Send: backup.SendNote()}
	for _, e := range d.cfg.Backup.Incoming {
		b.Receive = append(b.Receive, d.backup.Receive(ctx, e))
	}
	return b, nil
}
