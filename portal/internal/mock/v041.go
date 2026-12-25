package mock

// Simulation of TOTP (the real store, kept in memory) and the backup status.

import (
	"context"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/backup"
	"nasportal/internal/model"
	"nasportal/internal/totp"
)

func (s *Source) totpStore() *totp.Store {
	st := s.v04()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.totp == nil {
		st.totp = &totp.Store{}
	}
	return st.totp
}

func (s *Source) TOTPStatus(_ context.Context, user string) (model.TOTPStatus, error) {
	return s.totpStore().Status(user)
}

func (s *Source) TOTPStart(ctx context.Context, user string) (res model.TOTPStart, err error) {
	defer func() { s.audit(ctx, "totp.start", map[string]any{"name": user}, err, "") }()
	return s.totpStore().Start(user, "nas1 (Simulation)")
}

func (s *Source) TOTPConfirm(ctx context.Context, user, code string) (res model.TOTPConfirm, err error) {
	defer func() { s.audit(ctx, "totp.confirm", map[string]any{"name": user, "code": code}, err, "") }()
	return s.totpStore().Confirm(user, code)
}

func (s *Source) TOTPDisable(ctx context.Context, user, password, code string) (err error) {
	defer func() {
		s.audit(ctx, "totp.disable", map[string]any{"name": user, "password": password, "code": code}, err, "")
	}()
	if acc, err := auth.Authenticate(s.files, user, password); err != nil || acc.User != user {
		return model.Errorf(model.KindDenied, "wrong password")
	}
	return s.totpStore().Disable(user, code)
}

func (s *Source) TOTPVerify(ctx context.Context, user, code string) (res model.TOTPResult, err error) {
	defer func() {
		factor := "totp"
		if !totp.IsCodeFormat(totp.NormalizeCode(code)) {
			factor = "recovery"
		}
		if err == nil {
			factor = res.Factor
		}
		s.audit(ctx, "login", map[string]any{"user": user, "factor": factor}, err, "")
	}()
	return s.totpStore().Verify(user, code)
}

func (s *Source) BackupStatus(context.Context) (model.Backup, error) {
	now := time.Now()
	size := int64(1_234_567_890_123)
	b := model.Backup{Send: backup.SendNote(), Receive: []model.BackupReceive{}}
	for _, e := range s.cfg.Backup.Incoming {
		b.Receive = append(b.Receive, model.BackupReceive{Name: e.Name, Path: e.Path, Account: e.Account, Present: true,
			Size: &size, Files: 48211, LastChange: now.Add(-3*time.Hour - 12*time.Minute).Unix(),
			MeasuredAt: now.Add(-21 * time.Minute).Unix(), Keys: 1, KeysFile: s.cfg.Backup.KeyDir + "/" + e.Account + ".keys",
			LastLogin: &model.BackupLogin{Time: now.Add(-3*time.Hour - 14*time.Minute).Unix(), IP: "203.0.113.17", Method: "publickey"},
			Errors:    []string{}})
	}
	return b, nil
}

func (s *Source) Backup(ctx context.Context) (model.Backup, error) {
	b, err := s.BackupStatus(ctx)
	now := time.Now()
	for i, e := range s.cfg.Backup.Incoming {
		if i < len(b.Receive) {
			b.Receive[i].Snapshots = &model.BackupSnapshots{Share: e.ProtectingShare(), Count: 38,
				Newest: now.Add(-40 * time.Minute).Truncate(time.Hour).Unix()}
		}
	}
	return b, err
}
