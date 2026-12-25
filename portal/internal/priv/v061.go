package priv

// Helper operation for audit entries about trusted devices
// ("Trust this device"). The web process keeps the devices itself;
// only the audit log needs the helper.

import (
	"context"
	"regexp"
	"strings"

	"nasportal/internal/audit"
	"nasportal/internal/model"
)

// V061Backend are the privileged operations of the trusted-device audit.
type V061Backend interface {
	DeviceAudit(ctx context.Context, ev model.DeviceEvent) error
}

func init() {
	// not "mutating": the operation is the audit entry itself
	adminOps["device.audit"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		if a.DeviceEv == nil {
			return nil, model.Errorf(model.KindInvalid, "missing event")
		}
		return none(b.DeviceAudit(ctx, *a.DeviceEv))
	}}
}

var deviceIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// GeraetAuditEntry checks an event and turns it into audit log fields:
// action "geraet.<action>", parameters user, id, label and reason.
func DeviceAuditEntry(ev model.DeviceEvent) (string, map[string]any, error) {
	switch ev.Action {
	case "trusted", "used", "removed":
	default:
		return "", nil, model.Errorf(model.KindInvalid, "unknown device event %q", ev.Action)
	}
	clean := func(s string, max int) string {
		s = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, s)
		if len(s) > max {
			s = s[:max] + "…"
		}
		return s
	}
	params := map[string]any{"user": cleanUser(ev.User), "device": clean(ev.Label, 80)}
	if deviceIDRe.MatchString(ev.ID) {
		params["id"] = ev.ID
	}
	if ev.Reason != "" {
		params["reason"] = clean(ev.Reason, 200)
	}
	return "device." + ev.Action, params, nil
}

func (c Client) DeviceAudit(ctx context.Context, ev model.DeviceEvent) error {
	return c.call(ctx, "device.audit", Args{DeviceEv: &ev}, nil)
}

// GeraetAudit writes the event to the audit log.
func (d *Direct) DeviceAudit(ctx context.Context, ev model.DeviceEvent) error {
	action, params, err := DeviceAuditEntry(ev)
	if err != nil {
		return err
	}
	actor := actorOf(ctx)
	actor.User = cleanUser(actor.User)
	return (&audit.Log{Path: d.cfg.Admin.AuditLog}).Write(actor, action, params, nil, "")
}
