package priv

// Helper operation for audit entries of the single sign-on
// (OpenID Connect). The web process cannot write the audit log itself.

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"nasportal/internal/audit"
	"nasportal/internal/model"
)

// V060Backend are the privileged operations of the single sign-on audit.
type V060Backend interface {
	OIDCAudit(ctx context.Context, ev model.OIDCEvent) error
}

func init() {
	// not "mutating": the operation is the audit entry itself
	adminOps["oidc.audit"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		if a.OIDC == nil {
			return nil, model.Errorf(model.KindInvalid, "missing event")
		}
		return none(b.OIDCAudit(ctx, *a.OIDC))
	}}
}

var oidcClientRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// OIDCAuditEntry checks an event and turns it into audit log fields:
// action "oidc.<action>", parameters client and user, the denial as error.
func OIDCAuditEntry(ev model.OIDCEvent) (string, map[string]any, error, error) {
	switch ev.Action {
	case "login", "token", "logout":
	default:
		return "", nil, nil, model.Errorf(model.KindInvalid, "unknown OIDC event %q", ev.Action)
	}
	client := ev.Client
	if client != "" && !oidcClientRe.MatchString(client) {
		client = "<ungültig>"
	}
	params := map[string]any{"client": client}
	if u := cleanUser(ev.User); u != "" {
		params["user"] = u
	}
	var denial error
	if ev.Error != "" {
		msg := strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, ev.Error)
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		denial = errors.New(msg)
	}
	return "oidc." + ev.Action, params, denial, nil
}

func (c Client) OIDCAudit(ctx context.Context, ev model.OIDCEvent) error {
	return c.call(ctx, "oidc.audit", Args{OIDC: &ev}, nil)
}

// OIDCAudit writes the event to the audit log.
func (d *Direct) OIDCAudit(ctx context.Context, ev model.OIDCEvent) error {
	action, params, denial, err := OIDCAuditEntry(ev)
	if err != nil {
		return err
	}
	actor := actorOf(ctx)
	actor.User = cleanUser(actor.User)
	return (&audit.Log{Path: d.cfg.Admin.AuditLog}).Write(actor, action, params, denial, "")
}
