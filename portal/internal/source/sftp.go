package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/sftp"
)

var _ priv.SFTPBackend = (*Live)(nil)

func (l *Live) sftpBackend() (priv.SFTPBackend, error) {
	if b, ok := l.priv.(priv.SFTPBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the SFTP access is not available in this setup")
}

func (l *Live) SFTPStatus(ctx context.Context) (sftp.Status, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return sftp.Status{}, err
	}
	return b.SFTPStatus(ctx)
}

func (l *Live) SFTPPlan(ctx context.Context, req sftp.Request) (sftp.Plan, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return sftp.Plan{}, err
	}
	return b.SFTPPlan(ctx, req)
}

func (l *Live) SFTPTest(ctx context.Context, name string) (sftp.Plan, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return sftp.Plan{}, err
	}
	return b.SFTPTest(ctx, name)
}

func (l *Live) SFTPLog(ctx context.Context) ([]sftp.LogEntry, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return nil, err
	}
	return b.SFTPLog(ctx)
}

func (l *Live) SFTPApply(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.SFTPApply(ctx, req, confirm)
}

func (l *Live) SFTPAccountSave(ctx context.Context, in sftp.AccountInput, confirm string) (model.JobRef, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.SFTPAccountSave(ctx, in, confirm)
}

func (l *Live) SFTPAccountDelete(ctx context.Context, name, confirm string) (model.JobRef, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.SFTPAccountDelete(ctx, name, confirm)
}

func (l *Live) SFTPRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	b, err := l.sftpBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.SFTPRevert(ctx, confirm)
}
