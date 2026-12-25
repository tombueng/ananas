package priv

// Helper operation for the account status used by session checks.

import (
	"context"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
)

// V052Backend are the privileged operations of the account status.
type V052Backend interface {
	AccountStatus(ctx context.Context, user string) (model.AccountStatus, error)
}

func init() {
	adminOps["account.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.AccountStatus(ctx, a.Name)
	}}
}

func (c Client) AccountStatus(ctx context.Context, user string) (model.AccountStatus, error) {
	return callT[model.AccountStatus](c, ctx, "account.status", Args{Name: user})
}

// AccountStatus reads passwd/shadow/group: exists, locked, expired, groups.
func (d *Direct) AccountStatus(_ context.Context, user string) (model.AccountStatus, error) {
	st, err := auth.AccountStatus(d.files, user, time.Now())
	if err == nil && st.Exists {
		st.TOTPFP = d.totp.Fingerprint(user) // for trusted devices
		st.Origin = d.accessRule(user)
	}
	return st, err
}
