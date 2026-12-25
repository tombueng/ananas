package mock

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/cloudbackup"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.CloudBackupBackend = (*Source)(nil)

// mockCloudBackup keeps the demo state of the cloud backup (starts "not set up"). Bucket
// "no-such-bucket" -> missing, access key "BADKEY" -> rejected, bucket "existing-repo" ->
// repository exists (password "demo-password"), anything else -> empty bucket.
type mockCloudBackup struct {
	mu   sync.Mutex
	set  *model.CloudBackupSettings
	cred bool
}

func mockCloudMgr() *cloudbackup.Manager {
	cfg := config.Defaults().Backup.Cloud
	cfg.Enabled = true
	return &cloudbackup.Manager{Cfg: cfg}
}

func (s *Source) mockCloudCandidates() []string {
	var out []string
	for _, q := range mockSources {
		if strings.HasPrefix(q.path, "/volume1/") && !strings.Contains(q.path, "homeassistant-backup") {
			out = append(out, q.path)
		}
	}
	sort.Strings(out)
	return out
}

// mockCloudValid checks the target like the real code does (sources are checked against the demo folders).
func (s *Source) mockCloudValid(set model.CloudBackupSettings, plan bool) (model.CloudBackupSettings, error) {
	m := mockCloudMgr()
	srcs := set.Sources
	set.Sources = nil
	set, err := m.Normalize(set, false)
	if err != nil {
		return set, err
	}
	if !plan {
		return set, nil
	}
	cand := map[string]bool{}
	for _, c := range s.mockCloudCandidates() {
		cand[c] = true
	}
	if len(srcs) == 0 {
		return set, model.Errorf(model.KindInvalid, "choose at least one folder to back up")
	}
	for _, q := range srcs {
		if !cand[q] {
			return set, model.Errorf(model.KindInvalid, "folder %q does not exist", q)
		}
	}
	set.Sources = srcs
	if set.Day == "" {
		set.Day = m.Cfg.DefaultDay
	}
	if set.Time == "" {
		set.Time = m.Cfg.DefaultTime
	}
	if set.ThrottleMbit == 0 {
		set.ThrottleMbit = m.Cfg.DefaultThrottleMbit
	}
	if set.ThrottleMbit < 1 || set.ThrottleMbit > 10000 {
		return set, model.Errorf(model.KindInvalid, "the upload limit must be between 1 and 10000 Mbit/s")
	}
	return set, nil
}

func (s *Source) CloudBackupOverview(context.Context) (model.CloudBackupOverview, error) {
	m := &s.cloudMock
	m.mu.Lock()
	defer m.mu.Unlock()
	c := config.Defaults().Backup.Cloud
	o := model.CloudBackupOverview{Enabled: true, ScriptFound: true, KopiaFound: true, Job: cloudbackup.Job,
		Providers: cloudbackup.Providers, Candidates: s.mockCloudCandidates(),
		Defaults: model.CloudBackupSettings{Provider: "b2", Region: "us-west-004", Prefix: "ananas", Day: c.DefaultDay, Time: c.DefaultTime,
			ThrottleMbit: c.DefaultThrottleMbit, Sources: []string{"/volume1/homes", "/volume1/Dokumente", "/volume1/Familie"}}}
	if m.set != nil {
		cp := *m.set
		o.Configured, o.Settings = true, &cp
		o.CredentialsStored, o.PasswordStored = m.cred, true
		now := time.Now()
		o.LastRun = &model.CloudBackupRun{Start: now.Add(-30 * time.Hour).Unix(), End: now.Add(-29 * time.Hour).Unix(), OK: true}
	}
	return o, nil
}

func (s *Source) CloudBackupTest(_ context.Context, set model.CloudBackupSettings, c model.CloudBackupCredentials) (model.CloudBackupTest, error) {
	set, err := s.mockCloudValid(set, false)
	if err != nil {
		return model.CloudBackupTest{}, err
	}
	if cloudbackup.IsS3(set.Provider) && (c.AccessKey == "" || c.SecretKey == "") {
		return model.CloudBackupTest{}, model.Errorf(model.KindInvalid, "the access key is missing or has unexpected characters")
	}
	r := model.CloudBackupTest{Result: "new", Endpoint: set.Endpoint}
	switch {
	case c.AccessKey == "BADKEY":
		r.Result, r.Detail = "auth", "AccessDenied: the access key is not valid for this endpoint"
	case set.Bucket == "no-such-bucket":
		r.Result, r.Detail = "bucket", "NoSuchBucket: the specified bucket does not exist"
	case set.Bucket == "existing-repo":
		r.Result = "password_needed"
		if c.RepoPassword == "demo-password" {
			r.Result = "existing"
		} else if c.RepoPassword != "" {
			r.Result = "wrong_password"
		}
	case set.Provider == "sftp":
		r.Result, r.PublicKey = "ssh_key", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDemoKeyOnlyForTheMockData kopia-cloud@nas1"
	}
	return r, nil
}

func (s *Source) CloudBackupSizes(_ context.Context, paths []string) ([]model.CloudBackupSize, error) {
	cand := map[string]float64{}
	for _, q := range s.mockCloudCandidates() {
		for _, m := range mockSources {
			if m.path == q {
				cand[q] = m.size
			}
		}
	}
	var out []model.CloudBackupSize
	for _, p := range paths {
		gbs, ok := cand[p]
		if !ok {
			return nil, model.Errorf(model.KindInvalid, "folder %q does not exist", p)
		}
		out = append(out, model.CloudBackupSize{Path: p, Bytes: int64(gbs * 1e9), Known: true})
	}
	return out, nil
}

func (s *Source) CloudBackupSetup(ctx context.Context, set model.CloudBackupSettings, c model.CloudBackupCredentials, mode string) (model.CloudBackupSetupResult, error) {
	set, err := s.mockCloudValid(set, true)
	if err != nil {
		return model.CloudBackupSetupResult{}, err
	}
	t, err := s.CloudBackupTest(ctx, set, c)
	if err != nil {
		return model.CloudBackupSetupResult{}, err
	}
	m := &s.cloudMock
	res := model.CloudBackupSetupResult{Job: cloudbackup.Job}
	switch t.Result {
	case "new":
		if mode == "connect" {
			return res, model.Errorf(model.KindConflict, "no repository there")
		}
		res.State, res.RepoPassword = "created", "Qm7xK2pT9vLd4RnW8sYb3HcJ6uFe1ZaX5oGi0VtN"
	case "existing":
		res.State = "connected"
	case "password_needed", "wrong_password":
		return res, model.Errorf(model.KindConflict, "a repository exists there; its password is missing or wrong")
	default:
		return res, model.Errorf(model.KindConflict, "%s: %s", t.Result, t.Detail)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	set.Updated = time.Now().Unix()
	m.set, m.cred = &set, true
	return res, nil
}

func (s *Source) CloudBackupRun(context.Context) error {
	if s.cloudMock.set == nil {
		return model.Errorf(model.KindNotFound, "the cloud backup is not set up yet")
	}
	return nil
}

func (s *Source) CloudBackupDisable(_ context.Context, forget bool) error {
	m := &s.cloudMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set = nil
	if forget {
		m.cred = false
	}
	return nil
}

// mockCloudJob is the cloud job in the demo list of the history service.
func (s *Source) mockCloudJob(now time.Time) obj {
	m := &s.cloudMock
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.set == nil {
		return nil
	}
	last := lastRun("cloud", now)
	return obj{"name": "cloud", "from": obj{"host": "nas1", "folders": m.set.Sources},
		"destination": obj{"target": m.set.Label, "name": m.set.Label},
		"state":       "waiting", "first_backup": false, "next": tagStart(now).AddDate(0, 0, 3).Add(3 * time.Hour).Unix(),
		"finished_sources": []obj{},
		"total":            obj{"processed_b": 0, "uploaded_b": 0, "expected_b": 0, "remaining_s": 0},
		"last_success":     last["end"], "last_run": last, "days": daysList("cloud", now),
		"rate": obj{"mean_bps": nil, "current_bps": nil, "peak_bps": nil, "active_s": 0}}
}
