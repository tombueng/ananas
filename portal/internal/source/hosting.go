package source

import (
	"context"

	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.HostingBackend = (*Live)(nil)

func (l *Live) hosting() (priv.HostingBackend, error) {
	if b, ok := l.priv.(priv.HostingBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "websites are not available in this setup")
}

func (l *Live) HostingList(ctx context.Context) (hosting.Overview, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.Overview{}, err
	}
	return b.HostingList(ctx)
}

func (l *Live) HostingGet(ctx context.Context, id string) (hosting.SiteView, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.SiteView{}, err
	}
	return b.HostingGet(ctx, id)
}

func (l *Live) HostingApply(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	b, err := l.hosting()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.HostingApply(ctx, r)
}

func (l *Live) HostingLogs(ctx context.Context, id string, tail int) ([]string, error) {
	b, err := l.hosting()
	if err != nil {
		return nil, err
	}
	return b.HostingLogs(ctx, id, tail)
}

func (l *Live) HostingStats(ctx context.Context, id string) (hosting.Usage, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.Usage{}, err
	}
	return b.HostingStats(ctx, id)
}

func (l *Live) HostingDomainCheck(ctx context.Context, id, domain string) (hosting.DomainReport, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.DomainReport{}, err
	}
	return b.HostingDomainCheck(ctx, id, domain)
}

func (l *Live) HostingDomainCertificate(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	b, err := l.hosting()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.HostingDomainCertificate(ctx, r)
}

func (l *Live) HostingCronRuns(ctx context.Context, id string) ([]hosting.CronRun, error) {
	b, err := l.hosting()
	if err != nil {
		return nil, err
	}
	return b.HostingCronRuns(ctx, id)
}

func (l *Live) HostingDBStatus(ctx context.Context, id string) (hosting.DBStatus, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.DBStatus{}, err
	}
	return b.HostingDBStatus(ctx, id)
}

func (l *Live) HostingDBReveal(ctx context.Context, id, db string) (hosting.DBCredentials, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.DBCredentials{}, err
	}
	return b.HostingDBReveal(ctx, id, db)
}

func (l *Live) HostingSFTPStatus(ctx context.Context, id string) (hosting.SFTPStatus, error) {
	b, err := l.hosting()
	if err != nil {
		return hosting.SFTPStatus{}, err
	}
	return b.HostingSFTPStatus(ctx, id)
}

func (l *Live) HostingSFTPLog(ctx context.Context, id string) ([]hosting.SFTPLogEntry, error) {
	b, err := l.hosting()
	if err != nil {
		return nil, err
	}
	return b.HostingSFTPLog(ctx, id)
}
