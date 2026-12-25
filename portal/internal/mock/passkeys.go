package mock

// Simulation of the passkeys: the real WebAuthn service with an in-memory
// store. RP ID "localhost" (or the configured one), so a browser on
// https://localhost:5001 can register a real passkey for the demo accounts.

import (
	"context"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/webauthn"
)

func (s *Source) passkeys() *webauthn.Service {
	s.pkOnce.Do(func() {
		cfg := webauthn.Config{RPID: "localhost", RPName: "nas1 (Simulation)", AllowLocalhost: true,
			UV: s.cfg.Auth.PasskeyUserVerification}
		if id, origins, err := s.cfg.PasskeyRP(); err == nil {
			cfg.RPID, cfg.Origins = id, origins
		}
		s.pkSvc = webauthn.New(cfg, &webauthn.Store{})
	})
	return s.pkSvc
}

func (s *Source) pkOn() (*webauthn.Service, error) {
	if !s.cfg.Auth.Passkeys {
		return nil, model.Errorf(model.KindUnavailable, "passkeys are switched off ([auth] passkeys)")
	}
	return s.passkeys(), nil
}

func (s *Source) PasskeyList(_ context.Context, user string) (model.PasskeyList, error) {
	l, err := s.passkeys().Store.List(user)
	out := model.PasskeyList{Enabled: s.cfg.Auth.Passkeys, Passkeys: []model.Passkey{}, Max: webauthn.MaxPasskeys,
		UserVerification: s.passkeys().Cfg.UV}
	for _, c := range l {
		out.Passkeys = append(out.Passkeys, c.Public())
	}
	return out, err
}

func (s *Source) PasskeyRegStart(_ context.Context, user, password string) (webauthn.CreationOptions, error) {
	svc, err := s.pkOn()
	if err != nil {
		return webauthn.CreationOptions{}, err
	}
	if password != "" {
		if acc, err := auth.Authenticate(s.files, user, password); err != nil || acc.User != user {
			return webauthn.CreationOptions{}, model.Errorf(model.KindDenied, "wrong password")
		}
	}
	return svc.BeginRegistration(user, "")
}

func (s *Source) PasskeyRegFinish(ctx context.Context, user string, r webauthn.RegistrationResponse) (p model.Passkey, err error) {
	defer func() { s.audit(ctx, "passkey.add", map[string]any{"user": user, "id": p.ID, "name": p.Name}, err, "") }()
	svc, err := s.pkOn()
	if err != nil {
		return p, err
	}
	c, err := svc.FinishRegistration(user, r)
	if err != nil {
		return p, err
	}
	return c.Public(), nil
}

func (s *Source) PasskeyRename(ctx context.Context, user, id, name string) (err error) {
	defer func() { s.audit(ctx, "passkey.rename", map[string]any{"user": user, "id": id, "name": name}, err, "") }()
	return s.passkeys().Store.Rename(user, id, name)
}

func (s *Source) PasskeyDelete(ctx context.Context, user, id, password string) (err error) {
	defer func() { s.audit(ctx, "passkey.remove", map[string]any{"user": user, "id": id}, err, "") }()
	if password != "" {
		if acc, err := auth.Authenticate(s.files, user, password); err != nil || acc.User != user {
			return model.Errorf(model.KindDenied, "wrong password")
		}
	}
	return s.passkeys().Store.Delete(user, id)
}

func (s *Source) PasskeyLoginStart(_ context.Context, user string) (webauthn.RequestOptions, error) {
	svc, err := s.pkOn()
	if err != nil {
		return webauthn.RequestOptions{}, err
	}
	return svc.BeginLogin(user)
}

func (s *Source) PasskeyLoginFinish(ctx context.Context, expectUser string, r webauthn.AssertionResponse) (res model.PasskeyLogin, err error) {
	defer func() {
		user := expectUser
		if err == nil {
			user = res.User
		}
		s.audit(ctx, "login", map[string]any{"user": user, "factor": "passkey", "uv": res.UV}, err, "")
	}()
	svc, err := s.pkOn()
	if err != nil {
		return res, err
	}
	return svc.FinishLogin(expectUser, r)
}
