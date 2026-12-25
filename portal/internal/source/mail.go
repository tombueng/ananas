package source

import (
	"context"

	"nasportal/internal/mailcheck"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.MailBackend = (*Live)(nil)

func (l *Live) MailCheck(ctx context.Context, domain, selector string) (mailcheck.Report, error) {
	b, ok := l.priv.(priv.MailBackend)
	if !ok {
		return mailcheck.Report{}, model.Errorf(model.KindUnavailable, "the mail check is not available in this setup")
	}
	return b.MailCheck(ctx, domain, selector)
}
