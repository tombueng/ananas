package mock

import (
	"context"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
)

// AccountStatus: the login accounts of the mock (admin, gast) from its
// shadow data; users managed on the users page are checked there too.
func (s *Source) AccountStatus(ctx context.Context, user string) (model.AccountStatus, error) {
	st, err := auth.AccountStatus(s.files, user, time.Now())
	if err != nil || !st.Exists {
		return st, err
	}
	st.TOTPFP = s.totpStore().Fingerprint(user)
	st.Origin = s.accessRule(user)
	a := s.admin()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range a.users {
		if u.Name == user {
			if st.Name == "" {
				st.Name = u.FullName
			}
			st.Locked = st.Locked || u.Locked
			if len(u.Groups) > 0 {
				st.Groups = append([]string{}, u.Groups...)
			}
		}
	}
	return st, nil
}

// TestChangePassword sets a new password behind the portal's back (like
// `passwd` on the console) – for tests of the trusted devices.
func (s *Source) TestChangePassword(user, password string) {
	h, _ := auth.HashSHA512(password, auth.RandomToken(9)[:12])
	s.files.set(user, func(e *mockLogin) { e.hash = h })
}

// TestTOTPReset removes the second factor like `nasportal totp-reset`.
func (s *Source) TestTOTPReset(user string) { _ = s.totpStore().Reset(user) }
