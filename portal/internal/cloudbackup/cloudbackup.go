// Package cloudbackup manages the optional second Kopia target in the cloud
// (S3 compatible storage incl. Backblaze B2 and Wasabi, SFTP, rclone remote)
// next to the partner-site repository. The job is called "cloud" and is an ordinary
// Kopia job, so the history service and the backup page show it like the others.
//
// All privileged work is done by the root script ananas-cloud-backup. This package
// validates every input a second time, passes the values to the script through its
// environment (never as arguments, so they stay out of the process list), and reads
// the status files. Credentials are never stored, logged or returned here; the
// script writes them to a root-owned 0600 file. Program calls go through a Runner.
package cloudbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Job is the fixed name of the cloud job (kopia-cloud.service).
const Job = "cloud"

// Providers are the accepted provider names. The first four are S3 compatible.
var Providers = []string{"s3", "b2", "wasabi", "minio", "sftp", "rclone"}

// Runner starts a program with extra environment variables and returns its
// standard output. A failing program returns an *ExitError. It never uses a shell.
type Runner func(ctx context.Context, env []string, name string, args ...string) (string, error)

// ExitError is a program that ended with a non-zero status. Msg is its error output.
type ExitError struct {
	Code int
	Msg  string
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit %d: %s", e.Code, e.Msg) }

// ExecRunner is the real Runner.
func ExecRunner(ctx context.Context, env []string, name string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(append([]string{}, sysexec.Env...), env...)
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return out.String(), &ExitError{Code: ee.ExitCode(), Msg: strings.TrimSpace(errOut.String())}
		}
		return out.String(), err
	}
	return out.String(), nil
}

// Manager is the cloud backup. Without Cfg.Enabled every operation refuses.
type Manager struct {
	Cfg config.CloudBackup
	Run Runner
	// ExcludePaths are folders that are never offered as sources (other sites' repositories).
	ExcludePaths []string
	// LookPath finds the kopia program; nil = exec.LookPath.
	LookPath func(string) (string, error)
}

var (
	hostRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?$`)
	bucketRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	prefixRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,198}$`)
	regionRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,28}[a-z0-9])?$`)
	userRe     = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	sftpPathRe = regexp.MustCompile(`^/?[A-Za-z0-9._/-]{1,200}$`)
	remoteRe   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,40}:[A-Za-z0-9._/-]{0,200}$`)
	timeRe     = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	accessRe   = regexp.MustCompile(`^[A-Za-z0-9/+=_.:@-]{4,256}$`)
	secretRe   = regexp.MustCompile(`^[A-Za-z0-9/+=_.:@-]{8,256}$`)
	sourceRe   = regexp.MustCompile(`^/[A-Za-z0-9._/ +@=,()-]{1,300}$`)
	labelRe    = regexp.MustCompile(`[^A-Za-z0-9 ._:/-]`)
	hostKeyRe  = regexp.MustCompile(`^(ssh-|ecdsa-)[A-Za-z0-9@.-]*\s+[A-Za-z0-9+/=]+(\s+\S.*)?$`)
)

func invalid(format string, a ...any) error { return model.Errorf(model.KindInvalid, format, a...) }

// IsS3 reports whether the provider uses the S3 protocol.
func IsS3(p string) bool { return p == "s3" || p == "b2" || p == "wasabi" || p == "minio" }

// providerLabel is the short name used in the unit description.
func providerLabel(p string) string {
	switch p {
	case "s3":
		return "S3"
	case "b2":
		return "Backblaze B2"
	case "wasabi":
		return "Wasabi"
	case "minio":
		return "MinIO"
	case "sftp":
		return "SFTP"
	}
	return "rclone"
}

// Normalize validates the target and fills in what follows from it (endpoint
// default, trailing slash of the prefix, label). plan = also check sources, day,
// time and upload limit (needed for setup, not for the connection test).
func (m *Manager) Normalize(s model.CloudBackupSettings, plan bool) (model.CloudBackupSettings, error) {
	s.Provider = strings.TrimSpace(s.Provider)
	if !contains(Providers, s.Provider) {
		return s, invalid("unknown provider %q (s3, b2, wasabi, minio, sftp or rclone)", s.Provider)
	}
	s.Endpoint = strings.TrimSpace(s.Endpoint)
	if strings.HasPrefix(strings.ToLower(s.Endpoint), "http://") {
		return s, invalid("the endpoint must use https (http is refused)")
	}
	s.Endpoint = strings.TrimSuffix(strings.TrimPrefix(s.Endpoint, "https://"), "/")
	if s.Endpoint != "" && !hostRe.MatchString(s.Endpoint) {
		return s, invalid("the endpoint must be a host name with an optional port, for example s3.eu-central-1.wasabisys.com")
	}
	s.Bucket, s.Prefix, s.Region = strings.TrimSpace(s.Bucket), strings.TrimSpace(s.Prefix), strings.TrimSpace(s.Region)
	if s.Prefix != "" {
		if !prefixRe.MatchString(s.Prefix) || strings.Contains(s.Prefix, "..") || strings.Contains(s.Prefix, "//") {
			return s, invalid("the prefix may contain letters, digits and . _ - / only (no ..)")
		}
		s.Prefix = strings.TrimSuffix(s.Prefix, "/") + "/"
	}
	if s.Region != "" && !regionRe.MatchString(s.Region) {
		return s, invalid("invalid region")
	}
	switch {
	case IsS3(s.Provider):
		if !bucketRe.MatchString(s.Bucket) || strings.Contains(s.Bucket, "..") || strings.Contains(s.Bucket, ".-") || strings.Contains(s.Bucket, "-.") {
			return s, invalid("invalid bucket name (3 to 63 characters: a-z 0-9 . -)")
		}
		if s.Endpoint == "" {
			switch s.Provider {
			case "s3":
				s.Endpoint = "s3.amazonaws.com"
			case "b2":
				if s.Region == "" {
					return s, invalid("Backblaze B2 needs the region, for example us-west-004")
				}
				s.Endpoint = "s3." + s.Region + ".backblazeb2.com"
			case "wasabi":
				if s.Region == "" {
					return s, invalid("Wasabi needs the region, for example eu-central-1")
				}
				s.Endpoint = "s3." + s.Region + ".wasabisys.com"
			default:
				return s, invalid("MinIO needs the endpoint")
			}
		}
		s.User, s.Path, s.Remote = "", "", ""
	case s.Provider == "sftp":
		if s.Endpoint == "" {
			return s, invalid("SFTP needs the server")
		}
		if !userRe.MatchString(s.User) {
			return s, invalid("invalid SFTP user name")
		}
		if !sftpPathRe.MatchString(s.Path) || strings.Contains(s.Path, "..") {
			return s, invalid("invalid SFTP path")
		}
		s.Bucket, s.Prefix, s.Region, s.Remote = "", "", "", ""
	default: // rclone
		if !remoteRe.MatchString(s.Remote) || strings.Contains(s.Remote, "..") {
			return s, invalid("the rclone remote must look like name:path")
		}
		s.Endpoint, s.Bucket, s.Prefix, s.Region, s.User, s.Path = "", "", "", "", "", ""
	}
	s.Label = labelRe.ReplaceAllString(s.Label, "")
	if s.Label == "" {
		s.Label = providerLabel(s.Provider)
		switch {
		case s.Bucket != "":
			s.Label += " " + s.Bucket
		case s.Endpoint != "":
			s.Label += " " + s.Endpoint
		case s.Remote != "":
			s.Label += " " + strings.SplitN(s.Remote, ":", 2)[0]
		}
	}
	if len(s.Label) > 80 {
		s.Label = s.Label[:80]
	}
	if !plan {
		return s, nil
	}
	if s.Day == "" {
		s.Day = m.Cfg.DefaultDay
	}
	if !contains([]string{"daily", "mon", "tue", "wed", "thu", "fri", "sat", "sun"}, s.Day) {
		return s, invalid("invalid weekday (daily or mon … sun)")
	}
	if s.Time == "" {
		s.Time = m.Cfg.DefaultTime
	}
	if !timeRe.MatchString(s.Time) {
		return s, invalid("invalid time (HH:MM)")
	}
	if s.ThrottleMbit == 0 {
		s.ThrottleMbit = m.Cfg.DefaultThrottleMbit
	}
	if s.ThrottleMbit < 1 || s.ThrottleMbit > 10000 {
		return s, invalid("the upload limit must be between 1 and 10000 Mbit/s")
	}
	if len(s.Sources) == 0 {
		return s, invalid("choose at least one folder to back up")
	}
	if len(s.Sources) > 64 {
		return s, invalid("too many folders (at most 64)")
	}
	seen := map[string]bool{}
	for _, q := range s.Sources {
		if err := m.CheckSource(q); err != nil {
			return s, err
		}
		if seen[q] {
			return s, invalid("folder %q is listed twice", q)
		}
		seen[q] = true
	}
	return s, nil
}

// CheckSource accepts an existing folder below one of the source roots.
func (m *Manager) CheckSource(q string) error {
	if !sourceRe.MatchString(q) || filepath.Clean(q) != q {
		return invalid("invalid folder %q", q)
	}
	ok := false
	for _, r := range m.Cfg.SourceRoots {
		if q == r || strings.HasPrefix(q, r+"/") {
			ok = true
		}
	}
	if !ok {
		return invalid("folder %q is outside the allowed roots", q)
	}
	if st, err := os.Stat(q); err != nil || !st.IsDir() {
		return invalid("folder %q does not exist", q)
	}
	return nil
}

// checkCreds validates the secrets of a request for the provider.
func checkCreds(s model.CloudBackupSettings, c model.CloudBackupCredentials) (model.CloudBackupCredentials, error) {
	c.AccessKey, c.SecretKey = strings.TrimSpace(c.AccessKey), strings.TrimSpace(c.SecretKey)
	if IsS3(s.Provider) {
		if !accessRe.MatchString(c.AccessKey) {
			return c, invalid("the access key is missing or has unexpected characters")
		}
		if !secretRe.MatchString(c.SecretKey) {
			return c, invalid("the secret key is missing or has unexpected characters")
		}
	} else {
		c.AccessKey, c.SecretKey = "", ""
	}
	if strings.ContainsAny(c.RepoPassword, "\r\n\x00") || len(c.RepoPassword) > 200 {
		return c, invalid("invalid repository password")
	}
	if s.Provider == "sftp" {
		var ok []string
		for _, l := range strings.Split(strings.ReplaceAll(c.HostKey, "\r", ""), "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			if !hostKeyRe.MatchString(l) || len(l) > 2000 {
				return c, invalid("invalid host key line (expected: ssh-ed25519 AAAA…)")
			}
			ok = append(ok, l)
		}
		if len(ok) == 0 || len(ok) > 8 {
			return c, invalid("the server host key is required (known_hosts format)")
		}
		c.HostKey = strings.Join(ok, "\n")
	} else {
		c.HostKey = ""
	}
	return c, nil
}

func (m *Manager) env(s model.CloudBackupSettings, c model.CloudBackupCredentials, mode string) []string {
	e := []string{"CLOUD_PROVIDER=" + s.Provider, "CLOUD_ENDPOINT=" + s.Endpoint, "CLOUD_BUCKET=" + s.Bucket,
		"CLOUD_PREFIX=" + s.Prefix, "CLOUD_REGION=" + s.Region, "CLOUD_SFTP_USER=" + s.User, "CLOUD_SFTP_PATH=" + s.Path,
		"CLOUD_RCLONE_REMOTE=" + s.Remote, "CLOUD_LABEL=" + s.Label, "ANANAS_CLOUD_ENV_FILE=" + m.Cfg.EnvFile,
		"ANANAS_CLOUD_KOPIA_DIR=" + m.Cfg.KopiaDir, "KOPIA_LIB_DIR=" + m.Cfg.LibDir, "ANANAS_CLOUD_UNITS=" + m.Cfg.UnitDir,
		"ANANAS_CLOUD_TIMEOUT=" + strconv.Itoa(m.Cfg.TestSeconds)}
	if c.AccessKey != "" {
		e = append(e, "AWS_ACCESS_KEY_ID="+c.AccessKey, "AWS_SECRET_ACCESS_KEY="+c.SecretKey)
	}
	if c.RepoPassword != "" {
		e = append(e, "REPO_PASSWORD="+c.RepoPassword)
	}
	if c.HostKey != "" {
		e = append(e, "CLOUD_SFTP_HOSTKEY="+c.HostKey)
	}
	if mode != "" {
		e = append(e, "CLOUD_MODE="+mode)
	}
	if s.Day != "" {
		e = append(e, "CLOUD_DAY="+s.Day, "CLOUD_TIME="+s.Time, "CLOUD_THROTTLE_MBIT="+strconv.Itoa(s.ThrottleMbit),
			"CLOUD_SOURCES="+strings.Join(s.Sources, "\n"))
	}
	return e
}

// redact removes every secret of the request from a text (the script already
// does this; this is the second line).
func redact(text string, c model.CloudBackupCredentials) string {
	for _, v := range []string{c.SecretKey, c.AccessKey, c.RepoPassword} {
		if len(v) >= 4 {
			text = strings.ReplaceAll(text, v, "***")
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

func (m *Manager) ready() error {
	if !m.Cfg.Enabled {
		return model.Errorf(model.KindUnavailable, "the cloud backup is switched off ([backup.cloud] enabled = false)")
	}
	if st, err := os.Stat(m.Cfg.Script); err != nil || st.IsDir() {
		return model.Errorf(model.KindUnavailable, "the helper script %s is not installed", m.Cfg.Script)
	}
	return nil
}

var keyRe = regexp.MustCompile(`^[A-Z_]+$`)

func parseLines(out string) map[string]string {
	res := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimRight(l, "\r"), "="); ok && keyRe.MatchString(k) {
			res[k] = v
		}
	}
	return res
}

// scriptError turns a failing script run into an error without secrets.
func scriptError(err error, c model.CloudBackupCredentials) error {
	var ee *ExitError
	if errors.As(err, &ee) {
		msg := redact(strings.TrimPrefix(ee.Msg, "ananas-cloud-backup: "), c)
		switch ee.Code {
		case 2:
			return invalid("%s", msg)
		case 3, 4, 5, 6:
			return model.Errorf(model.KindConflict, "%s", msg)
		}
		return model.Errorf(model.KindInternal, "cloud backup script failed: %s", msg)
	}
	return model.Errorf(model.KindUnavailable, "cloud backup script not usable: %s", redact(err.Error(), c))
}

// Test connects to the storage with a throw-away Kopia configuration (time limit
// from [backup.cloud] test_seconds) and says whether a repository exists. It
// writes nothing but the SFTP key pair.
func (m *Manager) Test(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials) (model.CloudBackupTest, error) {
	if err := m.ready(); err != nil {
		return model.CloudBackupTest{}, err
	}
	s, err := m.Normalize(s, false)
	if err != nil {
		return model.CloudBackupTest{}, err
	}
	if c, err = checkCreds(s, c); err != nil {
		return model.CloudBackupTest{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(m.Cfg.TestSeconds+20)*time.Second)
	defer cancel()
	out, err := m.Run(ctx, m.env(s, c, ""), m.Cfg.Script, "test")
	if err != nil {
		var ee *ExitError
		if ctx.Err() != nil {
			return model.CloudBackupTest{Result: "network", Detail: "time limit exceeded", Endpoint: s.Endpoint}, nil
		}
		if errors.As(err, &ee) && ee.Code != 2 {
			return model.CloudBackupTest{Result: "other", Detail: redact(ee.Msg, c), Endpoint: s.Endpoint}, nil
		}
		return model.CloudBackupTest{}, scriptError(err, c)
	}
	kv := parseLines(out)
	res := kv["RESULT"]
	if !contains([]string{"new", "existing", "password_needed", "wrong_password", "auth", "bucket", "network", "tls", "ssh_key", "other"}, res) {
		res = "other"
	}
	return model.CloudBackupTest{Result: res, Detail: redact(kv["DETAIL"], c), PublicKey: kv["PUBLIC_KEY"], Endpoint: s.Endpoint}, nil
}

// Setup creates or connects the repository and writes job, units and timers.
// mode is "", "create" or "connect". The generated repository password is only in the answer.
func (m *Manager) Setup(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials, mode string) (model.CloudBackupSetupResult, error) {
	if err := m.ready(); err != nil {
		return model.CloudBackupSetupResult{}, err
	}
	if mode != "" && mode != "create" && mode != "connect" {
		return model.CloudBackupSetupResult{}, invalid("unknown mode %q", mode)
	}
	s, err := m.Normalize(s, true)
	if err != nil {
		return model.CloudBackupSetupResult{}, err
	}
	if c, err = checkCreds(s, c); err != nil {
		return model.CloudBackupSetupResult{}, err
	}
	if mode == "" {
		mode = "auto"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := m.Run(ctx, m.env(s, c, mode), m.Cfg.Script, "setup")
	if err != nil {
		return model.CloudBackupSetupResult{}, scriptError(err, c)
	}
	kv := parseLines(out)
	st := kv["STATE"]
	if st != "created" && st != "connected" {
		return model.CloudBackupSetupResult{}, model.Errorf(model.KindInternal, "the script gave no result")
	}
	return model.CloudBackupSetupResult{State: st, RepoPassword: kv["REPO_PASSWORD"], Job: Job}, nil
}

// Disable removes the job (timers and units). The repository password and the
// data in the cloud stay. forget also deletes the credentials file.
func (m *Manager) Disable(ctx context.Context, forget bool) error {
	if err := m.ready(); err != nil {
		return err
	}
	args := []string{"disable"}
	if forget {
		args = append(args, "forget")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err := m.Run(ctx, m.env(model.CloudBackupSettings{}, model.CloudBackupCredentials{}, ""), m.Cfg.Script, args...)
	if err != nil {
		return scriptError(err, model.CloudBackupCredentials{})
	}
	return nil
}

// RunNow starts the job right away (it only exists after the setup).
func (m *Manager) RunNow(ctx context.Context) error {
	if !m.Cfg.Enabled {
		return model.Errorf(model.KindUnavailable, "the cloud backup is switched off")
	}
	if !m.configured() {
		return model.Errorf(model.KindNotFound, "the cloud backup is not set up yet")
	}
	if _, err := m.Run(ctx, nil, "systemctl", "start", "--no-block", "kopia-"+Job+".service"); err != nil {
		return model.Errorf(model.KindUnavailable, "cannot start the job: %v", err)
	}
	return nil
}

func (m *Manager) configured() bool {
	st, err := os.Stat(filepath.Join(m.Cfg.UnitDir, "kopia-"+Job+".service"))
	return err == nil && st.Mode().IsRegular()
}

// Overview collects what the wizard shows. It reads files only and never
// contacts the cloud.
func (m *Manager) Overview(_ context.Context) model.CloudBackupOverview {
	c := m.Cfg
	o := model.CloudBackupOverview{Enabled: c.Enabled, Job: Job, Providers: Providers, Candidates: []string{},
		Defaults: model.CloudBackupSettings{Provider: c.Provider, Endpoint: c.Endpoint, Bucket: c.Bucket, Prefix: c.Prefix,
			Region: c.Region, Sources: append([]string{}, c.DefaultSources...), Day: c.DefaultDay, Time: c.DefaultTime,
			ThrottleMbit: c.DefaultThrottleMbit}}
	if st, err := os.Stat(c.Script); err == nil && !st.IsDir() {
		o.ScriptFound = true
	}
	lp := m.LookPath
	if lp == nil {
		lp = exec.LookPath
	}
	if _, err := lp("kopia"); err == nil {
		o.KopiaFound = true
	}
	if !c.Enabled {
		return o
	}
	o.Configured = m.configured()
	_, err := os.Stat(filepath.Join(c.LibDir, Job+".paused"))
	o.Paused = err == nil
	_, err = os.Stat(c.EnvFile)
	o.CredentialsStored = err == nil
	_, err = os.Stat(filepath.Join(c.KopiaDir, Job, "passwort"))
	o.PasswordStored = err == nil
	if b, err := os.ReadFile(filepath.Join(c.LibDir, Job+".target.json")); err == nil {
		var t model.CloudBackupSettings
		if json.Unmarshal(b, &t) == nil && t.Provider != "" {
			o.Settings = &t
		}
	}
	o.Candidates = m.candidates()
	o.Sizes = m.knownSizes()
	o.LastRun = m.lastRun()
	return o
}

func (m *Manager) candidates() []string {
	out := []string{}
	skip := map[string]bool{}
	for _, e := range m.Cfg.Exclude {
		skip[e] = true
	}
	for _, p := range m.ExcludePaths {
		skip[p] = true
	}
	for _, root := range m.Cfg.SourceRoots {
		ents, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range ents {
			n := e.Name()
			p := filepath.Join(root, n)
			if !e.IsDir() || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "@") || strings.HasPrefix(n, "#") ||
				skip[n] || skip[p] || !sourceRe.MatchString(p) {
				continue
			}
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// knownSizes reads the sizes Kopia estimated in the background (kopia-sizes):
// "path TAB bytes TAB files TAB epoch" per source.
func (m *Manager) knownSizes() []model.CloudBackupSize {
	var out []model.CloudBackupSize
	b, err := os.ReadFile(filepath.Join(m.Cfg.LibDir, Job+".sizes"))
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		s := model.CloudBackupSize{Path: f[0], Bytes: n, Known: true}
		if len(f) > 2 {
			s.Files, _ = strconv.ParseInt(f[2], 10, 64)
		}
		if len(f) > 3 {
			s.Measured, _ = strconv.ParseInt(f[3], 10, 64)
		}
		out = append(out, s)
	}
	return out
}

func (m *Manager) lastRun() *model.CloudBackupRun {
	b, err := os.ReadFile(filepath.Join(m.Cfg.LibDir, Job+".runs"))
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	var r struct {
		Start int64 `json:"start"`
		End   int64 `json:"ende"`
		RC    int   `json:"rc"`
	}
	if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &r) != nil {
		return nil
	}
	return &model.CloudBackupRun{Start: r.Start, End: r.End, OK: r.RC == 0}
}

// Sizes measures the chosen folders with du (time limit about 90 s in total;
// folders that take longer are reported as unknown). Only the size is shown, no price.
func (m *Manager) Sizes(ctx context.Context, paths []string) ([]model.CloudBackupSize, error) {
	if !m.Cfg.Enabled {
		return nil, model.Errorf(model.KindUnavailable, "the cloud backup is switched off")
	}
	if len(paths) == 0 || len(paths) > 64 {
		return nil, invalid("give 1 to 64 folders")
	}
	for _, p := range paths {
		if err := m.CheckSource(p); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out := make([]model.CloudBackupSize, 0, len(paths))
	for _, p := range paths {
		s := model.CloudBackupSize{Path: p}
		pctx, pcancel := context.WithTimeout(ctx, 30*time.Second)
		res, err := m.Run(pctx, nil, "du", "-sbx", "--", p)
		pcancel()
		if f := strings.Fields(res); len(f) > 0 {
			if n, perr := strconv.ParseInt(f[0], 10, 64); perr == nil && (err == nil || res != "") {
				s.Bytes, s.Known = n, err == nil
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
