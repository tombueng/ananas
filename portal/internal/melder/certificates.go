package melder

// Certificate check of nasmelder ([checks.certificates]): read and add files
// (assistant "Certificates"). As with the channels, the file is changed
// line by line, everything else stays.

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// CertCheck: the section [checks.certificates].
type CertCheck struct {
	Enabled  bool     `toml:"enabled"`
	Files    []string `toml:"files"`
	WarnDays int      `toml:"warn_days"`
	CritDays int      `toml:"crit_days"`
}

// ParseCertCheck reads [checks.certificates] (nasmelder defaults: 21/7 days).
func ParseCertCheck(data []byte) (CertCheck, error) {
	var doc struct {
		Checks struct {
			Certificates *CertCheck `toml:"certificates"`
		} `toml:"checks"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return CertCheck{}, fmt.Errorf("config.toml: %w", err)
	}
	c := CertCheck{WarnDays: 21, CritDays: 7}
	if p := doc.Checks.Certificates; p != nil {
		c.Enabled, c.Files = p.Enabled, p.Files
		if p.WarnDays > 0 {
			c.WarnDays = p.WarnDays
		}
		if p.CritDays > 0 {
			c.CritDays = p.CritDays
		}
	}
	if c.Files == nil {
		c.Files = []string{}
	}
	return c, nil
}

// AddCertFiles adds files to files (existing ones stay, order
// stays) and enables the check.
func AddCertFiles(text []byte, add []string) ([]byte, error) {
	cur, err := ParseCertCheck(text)
	if err != nil {
		return nil, err
	}
	files := append([]string{}, cur.Files...)
	for _, f := range add {
		if !filepath.IsAbs(f) || hasCtl(f) || strings.ContainsAny(f, `"\`) {
			return nil, model.Errorf(model.KindInvalid, "invalid file name %q", f)
		}
		f = filepath.Clean(f)
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	lines := strings.Split(strings.TrimRight(string(text), "\n"), "\n")
	if len(text) == 0 {
		lines = nil
	}
	lines = setKeys(lines, "checks.certificates", map[string]string{
		"enabled": "true", "files": tomlArray(files),
	}, []string{"enabled", "files"})
	out := []byte(strings.Join(lines, "\n") + "\n")
	got, err := ParseCertCheck(out)
	if err != nil {
		return nil, model.Errorf(model.KindInternal, "edited configuration does not parse: %v", err)
	}
	var anyDoc map[string]any
	if _, err := toml.Decode(string(out), &anyDoc); err != nil {
		return nil, model.Errorf(model.KindInternal, "edited configuration does not parse: %v", err)
	}
	if !got.Enabled || !slices.Equal(got.Files, files) || got.WarnDays != cur.WarnDays || got.CritDays != cur.CritDays {
		return nil, model.Errorf(model.KindInternal, "edited configuration differs from the request")
	}
	return out, nil
}

// CertCheck reads the setting from the configuration file.
func (m *Manager) CertCheck() (CertCheck, error) {
	data, err := m.read()
	if err != nil {
		return CertCheck{}, err
	}
	return ParseCertCheck(data)
}

// WatchCerts adds files to the certificate check, restarts nasmelder
// and restores the old state if it fails to start.
func (m *Manager) WatchCerts(ctx context.Context, files []string) error {
	data, err := m.read()
	if err != nil {
		return err
	}
	out, err := AddCertFiles(data, files)
	if err != nil {
		return err
	}
	if string(out) == string(data) {
		return nil
	}
	bs, err := fsx.NewBackupSet(m.BackupDir, m.now())
	if err != nil {
		return err
	}
	if _, err := bs.Save(m.Config); err != nil {
		return err
	}
	if err := fsx.WriteFileAtomic(m.Config, out, 0o640); err != nil {
		return err
	}
	if err := m.restartAndCheck(ctx); err != nil {
		_ = bs.Restore(m.Config)
		_, _ = m.Run(ctx, "", "systemctl", "restart", m.Unit)
		return model.Errorf(model.KindInternal, "nasmelder did not start with the new settings; previous settings restored (backup %s): %v", bs.Dir, err)
	}
	return nil
}
