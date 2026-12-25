package melder

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Manager changes the nasmelder channels (root helper only).
type Manager struct {
	Config    string // /etc/nasmelder/config.toml
	Unit      string // nasmelder.service
	Binary    string // /usr/bin/nasmelder
	BackupDir string
	Run       sysexec.Cmd
	Now       func() time.Time
	Settle    time.Duration // wait after the restart before checking the unit
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) read() ([]byte, error) {
	if m.Config == "" {
		return nil, model.Errorf(model.KindUnavailable, "melder.config is empty – settings page disabled")
	}
	data, err := os.ReadFile(m.Config)
	if errors.Is(err, os.ErrNotExist) {
		return nil, model.Errorf(model.KindUnavailable, "%s missing – nasmelder not installed", m.Config)
	}
	return data, err
}

// Settings returns the channels with secrets masked.
func (m *Manager) Settings() (model.MelderSettings, error) {
	s := model.MelderSettings{File: m.Config, Unit: m.Unit}
	data, err := m.read()
	if err != nil {
		s.Error = err.Error()
		if model.KindOf(err) == model.KindUnavailable {
			return s, nil
		}
		return s, err
	}
	ch, sec, err := ParseChannels(data)
	if err != nil {
		s.Error = err.Error()
		return s, nil
	}
	ch.Ntfy.TokenSet = SecretPresent(sec.TokenFile)
	ch.Mail.PasswordSet = SecretPresent(sec.PasswordFile)
	s.Available, s.Channels = true, ch
	return s, nil
}

// secretPath keeps a configured secret file inside the configuration
// directory; anything else gets the default name there.
func (m *Manager) secretPath(configured, def string) string {
	dir := filepath.Dir(m.Config)
	if configured != "" && filepath.IsAbs(configured) && filepath.Dir(filepath.Clean(configured)) == dir {
		return filepath.Clean(configured)
	}
	return filepath.Join(dir, filepath.Base(def))
}

// ownSecret: an existing secret file inside the configuration directory
// (only those are ever deleted).
func (m *Manager) ownSecret(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Dir(filepath.Clean(path)) == filepath.Dir(m.Config) && SecretPresent(path)
}

type secretChange struct {
	path, value string // value "" = remove after success
	existed     bool
}

// Save validates and writes the channels, restarts nasmelder and restores
// the previous files if it does not come up again.
func (m *Manager) Save(ctx context.Context, ch model.MelderChannels) error {
	data, err := m.read()
	if err != nil {
		return err
	}
	_, sec, err := ParseChannels(data)
	if err != nil {
		return model.Errorf(model.KindInvalid, "%v", err)
	}
	var changes []secretChange

	tokenFile := sec.TokenFile
	switch {
	case ch.Ntfy.Token != "":
		tokenFile = m.secretPath(sec.TokenFile, DefaultTokenFile)
		changes = append(changes, secretChange{path: tokenFile, value: ch.Ntfy.Token})
	case ch.Ntfy.ClearTok:
		if m.ownSecret(tokenFile) {
			changes = append(changes, secretChange{path: filepath.Clean(tokenFile)})
		}
		tokenFile = ""
	case !SecretPresent(tokenFile):
		tokenFile = "" // a reference to a missing file would stop nasmelder
	}
	tokenSet := tokenFile != ""

	passFile := sec.PasswordFile
	switch {
	case ch.Mail.Password != "":
		passFile = m.secretPath(sec.PasswordFile, DefaultPasswordFile)
		changes = append(changes, secretChange{path: passFile, value: ch.Mail.Password})
	case ch.Mail.ClearPass:
		if m.ownSecret(passFile) {
			changes = append(changes, secretChange{path: filepath.Clean(passFile)})
		}
		passFile = ""
	}
	passSet := ch.Mail.Password != "" || (!ch.Mail.ClearPass && SecretPresent(passFile))

	if err := Validate(ch, tokenSet, passSet); err != nil {
		return err
	}
	out, err := Apply(data, ch, tokenFile, passFile)
	if err != nil {
		return err
	}
	if bytes.Equal(out, data) && len(changes) == 0 {
		return nil
	}

	bs, err := fsx.NewBackupSet(m.BackupDir, m.now())
	if err != nil {
		return err
	}
	if _, err := bs.Save(m.Config); err != nil {
		return err
	}
	for i := range changes {
		_, statErr := os.Stat(changes[i].path)
		changes[i].existed = statErr == nil
		if changes[i].existed {
			if _, err := bs.Save(changes[i].path); err != nil {
				return err
			}
		}
	}
	restore := func() {
		_ = bs.Restore(m.Config)
		for _, c := range changes {
			if c.existed {
				_ = bs.Restore(c.path)
				_ = os.Chmod(c.path, 0o600)
			} else {
				_ = os.Remove(c.path)
			}
		}
	}
	for _, c := range changes {
		if c.value == "" {
			continue
		}
		if err := fsx.WriteFileAtomic(c.path, []byte(c.value+"\n"), 0o600); err != nil {
			restore()
			return err
		}
		if err := os.Chmod(c.path, 0o600); err != nil { // an old file may have had wider rights
			restore()
			return err
		}
	}
	if err := fsx.WriteFileAtomic(m.Config, out, 0o644); err != nil {
		restore()
		return err
	}
	if err := m.restartAndCheck(ctx); err != nil {
		restore()
		_, _ = m.Run(ctx, "", "systemctl", "restart", m.Unit)
		return model.Errorf(model.KindInternal, "nasmelder did not start with the new settings; previous settings restored (backup %s): %v", bs.Dir, err)
	}
	for _, c := range changes {
		if c.value == "" {
			_ = os.Remove(c.path) // the copy stays in the backup set
		}
	}
	return nil
}

func (m *Manager) restartAndCheck(ctx context.Context) error {
	if m.Unit == "" {
		return nil
	}
	if out, err := m.Run(ctx, "", "systemctl", "restart", m.Unit); err != nil {
		return errors.New(out)
	}
	settle := m.Settle
	if settle == 0 {
		settle = 2 * time.Second
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(settle):
	}
	state, _ := m.Run(ctx, "", "systemctl", "is-active", m.Unit)
	if strings.TrimSpace(state) == "active" {
		return nil
	}
	journal, _ := m.Run(ctx, "", "journalctl", "-u", m.Unit, "-n", "5", "--no-pager", "-o", "cat")
	return errors.New(strings.TrimSpace(state + ": " + journal))
}

// Test sends a test message through one channel.
func (m *Manager) Test(ctx context.Context, channel string) (model.MelderTest, error) {
	var cmd string
	switch channel {
	case "ntfy":
		cmd = "test-ntfy"
	case "mail":
		cmd = "test-mail"
	default:
		return model.MelderTest{}, model.Errorf(model.KindInvalid, "channel must be ntfy or mail")
	}
	if _, err := m.read(); err != nil {
		return model.MelderTest{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	out, err := m.Run(ctx, "", m.Binary, "--config", m.Config, cmd)
	if len(out) > 4000 {
		out = out[:4000] + "…"
	}
	return model.MelderTest{OK: err == nil, Output: out}, nil
}
