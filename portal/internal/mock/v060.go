package mock

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

// OIDCAudit writes single sign-on events to the mock's audit log.
func (s *Source) OIDCAudit(ctx context.Context, ev model.OIDCEvent) error {
	action, params, denial, err := priv.OIDCAuditEntry(ev)
	if err != nil {
		return err
	}
	s.audit(ctx, action, params, denial, "")
	return nil
}

// GeraetAudit writes trusted-device events to the mock's audit log.
func (s *Source) DeviceAudit(ctx context.Context, ev model.DeviceEvent) error {
	action, params, err := priv.DeviceAuditEntry(ev)
	if err != nil {
		return err
	}
	s.audit(ctx, action, params, nil, "")
	return nil
}
