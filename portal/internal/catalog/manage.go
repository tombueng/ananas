package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nasportal/internal/appprogress"
	"nasportal/internal/fsx"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

// Marker is the content of .nasportal-katalog.json.
type Marker struct {
	ID          string `json:"id"`
	Image       string `json:"image"`
	InstalledAt int64  `json:"installed_at"`
	InstalledBy string `json:"installed_by"`
	Removed     bool   `json:"removed"`
	RemovedAt   int64  `json:"removed_at,omitempty"`
}

// Manager installs and removes catalogue apps (root helper only).
type Manager struct {
	Templates fs.FS
	AppsDir   string
	Reserved  []int
	Root      string // "/" (for /proc/net)
	BackupDir string
	// RecipeDir (optional, root-owned, e.g. /var/lib/ananas/app-recipes) receives a copy of
	// every backup recipe on SyncBackupSpecs; ananas-app-dump reads it instead of the app folder.
	RecipeDir  string
	Host       Host
	Containers func(ctx context.Context) ([]model.Container, error)
	Compose    []string // "docker compose" (stacks.ComposeCmd)
	Env        []string // environment of compose
	Now        func() time.Time
	Chown      func(path string, uid, gid int) error // os.Lchown; replaceable in tests
	// RemoveImage deletes an image without force (docker.Client.RemoveImage);
	// Docker refuses with KindBusy while any container still uses it.
	RemoveImage func(ctx context.Context, ref string) error
	// Progress is the interval of the progress line during the quiet pull.
	Progress time.Duration
	// Arch is the architecture of the device (amd64, arm64, armv7); "" = HostArch().
	Arch string
	// DockerSocket: when set and the file does not exist, Docker is not installed and the
	// catalogue is reported as unavailable (no Docker on small devices).
	DockerSocket string

	// customisation (anpassung.go); all optional, replaceable in tests
	SSO        SSOBackend     // sign-in service of the portal; nil = not available
	Gateway    GatewayBackend // nginx in front of the apps; nil = direct ports
	PortOffset int            // internal port = web port + offset
	LocalURL   func(Meta) string
	HTTPGet    func(ctx context.Context, url string) (int, []byte, error)
	Exec       func(ctx context.Context, dir string, args []string) (string, error)
	Poll       time.Duration // interval while waiting for the app
	Wait       time.Duration // longest wait for the app
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) chown(p string, uid, gid int) error {
	if m.Chown != nil {
		return m.Chown(p, uid, gid)
	}
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Lchown(p, uid, gid)
}

func (m *Manager) templates() ([]Template, []error) { return Load(m.Templates) }

// ProgressEntries lists the templates with a [progress] table (compose
// project = app id).
func (m *Manager) ProgressEntries() []appprogress.Entry {
	ts, _ := m.templates()
	var out []appprogress.Entry
	for _, t := range ts {
		if t.Meta.Progress != nil {
			out = append(out, appprogress.Entry{App: t.Meta.ID, Name: t.Meta.Name, Project: t.Meta.ID, Spec: *t.Meta.Progress})
		}
	}
	return out
}

func (m *Manager) find(id string) (Template, error) {
	if !ValidID(id) {
		return Template{}, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	}
	ts, _ := m.templates()
	for _, t := range ts {
		if t.Meta.ID == id {
			return t, nil
		}
	}
	return Template{}, model.Errorf(model.KindNotFound, "app %q is not in the catalogue", id)
}

// Dir is the folder of an installed app.
func (m *Manager) Dir(id string) string { return filepath.Join(m.AppsDir, id) }

// ReadMarker returns the marker of an app folder (nil = none).
func ReadMarker(dir string) *Marker {
	b, err := os.ReadFile(filepath.Join(dir, MarkerFile))
	if err != nil {
		if b, err = os.ReadFile(filepath.Join(dir, OldMarkerFile)); err != nil {
			return nil
		}
	}
	var mk Marker
	if json.Unmarshal(b, &mk) != nil || mk.ID != filepath.Base(dir) {
		return nil
	}
	return &mk
}

func writeMarker(dir string, mk Marker) error {
	b, _ := json.MarshalIndent(mk, "", "  ")
	b = append(b, '\n')
	// the old name too, as long as older ananas-appupdate versions only know that one
	_ = fsx.WriteFileAtomic(filepath.Join(dir, OldMarkerFile), b, 0o644)
	return fsx.WriteFileAtomic(filepath.Join(dir, MarkerFile), b, 0o644)
}

func (m *Manager) containers(ctx context.Context) []model.Container {
	if m.Containers == nil {
		return nil
	}
	c, _ := m.Containers(ctx)
	return c
}

func (m *Manager) usage(ctx context.Context, ts []Template) Usage {
	u := Usage{Reserved: m.Reserved, Listeners: Listeners(m.Root), Containers: m.containers(ctx), Others: map[string][]Port{}}
	for _, t := range ts {
		if mk := ReadMarker(m.Dir(t.Meta.ID)); mk != nil && !mk.Removed {
			u.Others[t.Meta.ID] = t.Meta.PortList()
		}
	}
	return u
}

// State lists the catalogue with installation state and port conflicts.
func (m *Manager) State(ctx context.Context) model.Catalog {
	k := model.Catalog{AppsDir: m.AppsDir, Apps: []model.CatalogApp{}, HostArch: m.arch()}
	ts, errs := m.templates()
	if len(errs) > 0 {
		var s []string
		for _, e := range errs {
			s = append(s, e.Error())
		}
		k.Error = strings.Join(s, "; ")
	}
	k.Available = len(ts) > 0
	if m.DockerSocket != "" {
		if _, err := os.Stat(m.DockerSocket); errors.Is(err, fs.ErrNotExist) {
			k.Available = false
			k.Error = "Docker is not installed on this device"
		}
	}
	if m.SSO != nil {
		k.Issuer = m.SSO.Issuer()
		k.SSOAvailable = k.Issuer != ""
	}
	u := m.usage(ctx, ts)
	for _, t := range ts {
		a := t.App()
		a.RunsHere = t.Meta.RunsOn(m.arch())
		dir := m.Dir(t.Meta.ID)
		if st, err := os.Lstat(dir); err == nil && st.IsDir() {
			a.DataPresent = true
			a.Dir = dir
		}
		mk := ReadMarker(dir)
		if mk != nil && !mk.Removed {
			a.Installed, a.InstalledAt = true, mk.InstalledAt
			a.Customization = ReadCustomization(dir).api()
			if a.Backup != nil {
				a.Backup.LastDump = readDumpState(dir)
			}
			if env := ParseEnv(readFile(filepath.Join(dir, ".env"))); env["WEB_BIND"] != "" && m.gatewayHost() != "" {
				a.Gateway, a.HTTPSURL = true, m.publicURL(t, m.gatewayHost())+a.WebPath
			}
		}
		for _, c := range u.Containers {
			if c.Project == t.Meta.ID {
				a.Containers++
				if c.State == "running" {
					a.Running++
				}
			}
		}
		if !a.Installed {
			// bind addresses are only known after generation; LAN IP is the usual one
			values := map[string]string{}
			for _, e := range t.Meta.Env {
				if e.Generate == "lan_ip" && m.Host.LANIP != nil {
					values[e.Name], _ = m.Host.LANIP()
				}
			}
			a.Conflicts = append(Conflicts(t.Meta, values, u), foreign(t.Meta.ID, dir, a.DataPresent, mk, u.Containers)...)
		}
		k.Apps = append(k.Apps, a)
	}
	return k
}

func (m *Manager) composeArgs(dir, id string, args ...string) []string {
	base := m.Compose
	if len(base) == 0 {
		base = []string{"docker", "compose"}
	}
	out := append([]string{}, base...)
	out = append(out, "-f", filepath.Join(dir, "compose.yaml"), "--project-directory", dir, "-p", id,
		"--env-file", filepath.Join(dir, ".env"))
	return append(out, args...)
}

// foreign reports a folder or compose project of the same name that the
// catalogue did not create (it would be overwritten or clash).
func foreign(id, dir string, present bool, mk *Marker, cts []model.Container) []string {
	var out []string
	if present && mk == nil {
		out = append(out, "folder "+dir+" (not created by the catalogue)")
	}
	if mk == nil {
		for _, c := range cts {
			if c.Project == id {
				out = append(out, "compose project "+id+" (container "+c.Name+")")
				break
			}
		}
	}
	return out
}

// Install prepares an app folder and returns the job that pulls the images
// and starts the containers. Checks: valid id, notice accepted, the app
// folder is new or was created by the catalogue and is not installed, no
// port conflicts.
func (m *Manager) Install(ctx context.Context, id string, accept bool, actor string) (string, jobs.Runner, error) {
	dir, run, _, err := m.InstallWithCredentials(ctx, id, accept, actor)
	return dir, run, err
}

// InstallWithCredentials is Install and also returns the generated values
// marked show = true (initial passwords) – for the API answer only.
func (m *Manager) InstallWithCredentials(ctx context.Context, id string, accept bool, actor string) (string, jobs.Runner, []model.Credential, error) {
	t, err := m.find(id)
	if err != nil {
		return "", nil, nil, err
	}
	if err := m.archError(t.Meta); err != nil {
		return "", nil, nil, err
	}
	if t.Meta.NeedsAck && !accept {
		return "", nil, nil, model.Errorf(model.KindInvalid, "this app needs the notice to be accepted (accept_notice)")
	}
	if st, err := os.Stat(m.AppsDir); err != nil || !st.IsDir() {
		return "", nil, nil, model.Errorf(model.KindUnavailable, "app folder %s does not exist", m.AppsDir)
	}
	dir := m.Dir(id)
	existing := map[string]string{}
	var oldMarker *Marker
	if st, err := os.Lstat(dir); err == nil {
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", nil, nil, model.Errorf(model.KindConflict, "%s exists and is not a folder", dir)
		}
		oldMarker = ReadMarker(dir)
		switch {
		case oldMarker == nil:
			return "", nil, nil, model.Errorf(model.KindConflict, "%s already exists and was not created by the catalogue – move or rename it first", dir)
		case !oldMarker.Removed:
			return "", nil, nil, model.Errorf(model.KindConflict, "%s is already installed", t.Meta.Name)
		}
		if b, err := os.ReadFile(filepath.Join(dir, ".env")); err == nil {
			existing = ParseEnv(b) // keep secrets of the earlier installation
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", nil, nil, err
	}
	if oldMarker == nil {
		if f := foreign(id, dir, false, nil, m.containers(ctx)); len(f) > 0 {
			return "", nil, nil, model.Errorf(model.KindConflict, "%s already exists outside the catalogue", f[0])
		}
	}
	values, err := m.Host.Values(t.Meta, existing)
	if err != nil {
		return "", nil, nil, model.Errorf(model.KindInvalid, "%v", err)
	}
	// the gateway in front (nginx + certificate present) or the direct port as shipped
	// (apps with [service], e.g. game servers, have no web port and never go behind the gateway)
	if t.Meta.Service != nil {
		// nothing to set
	} else if gv, err := m.gatewayValues(ctx, t, values, m.gatewayOK()); err == nil {
		for k, v := range gv {
			values[k] = v
		}
	} else if gv, err := m.gatewayValues(ctx, t, values, false); err == nil {
		for k, v := range gv {
			values[k] = v
		}
	}
	ts, _ := m.templates()
	if c := Conflicts(t.Meta, values, m.usage(ctx, ts)); len(c) > 0 {
		return "", nil, nil, model.Errorf(model.KindConflict, "%s", describe(c))
	}
	envText, err := EnvText(t.Meta, values)
	if err != nil {
		return "", nil, nil, model.Errorf(model.KindInvalid, "%v", err)
	}

	uid, gid := ownerIDs(t.Meta.Owner)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", nil, nil, err
	}
	// root-owned, no group write: a default ACL of apps_dir must not let
	// others change compose.yaml, .env or the marker
	if err := os.Chmod(dir, 0o750); err != nil {
		return "", nil, nil, err
	}
	if os.Geteuid() == 0 {
		os.Lchown(dir, 0, 0)
	}
	if oldMarker != nil {
		bs, err := fsx.NewBackupSet(m.BackupDir, m.now())
		if err != nil {
			return "", nil, nil, err
		}
		for _, f := range []string{"compose.yaml", ".env"} {
			if _, err := bs.Save(filepath.Join(dir, f)); err != nil {
				return "", nil, nil, err
			}
		}
	}
	folders := append([]string{}, t.Meta.Folders...)
	for _, e := range t.Meta.Env {
		if strings.HasPrefix(e.Generate, "dir:") && strings.HasPrefix(values[e.Name], "./") {
			folders = append(folders, strings.TrimPrefix(values[e.Name], "./"))
		}
	}
	for _, f := range folders {
		p := filepath.Join(dir, f)
		if !folderRe.MatchString(f) || filepath.Dir(p) != filepath.Clean(dir) {
			return "", nil, nil, model.Errorf(model.KindInvalid, "folder %q must be a direct subfolder of the app folder", f)
		}
		if st, err := os.Lstat(p); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return "", nil, nil, model.Errorf(model.KindConflict, "%s is a symbolic link", p)
			}
			continue // existing data stays as it is
		}
		if err := os.Mkdir(p, 0o750); err != nil {
			return "", nil, nil, err
		}
		if err := m.chown(p, uid, gid); err != nil {
			return "", nil, nil, err
		}
	}
	if err := fsx.WriteFileAtomic(filepath.Join(dir, "compose.yaml"), t.Compose, 0o644); err != nil {
		return "", nil, nil, err
	}
	envPath := filepath.Join(dir, ".env")
	if err := fsx.WriteFileAtomic(envPath, []byte(envText), 0o600); err != nil {
		return "", nil, nil, err
	}
	if err := os.Chmod(envPath, 0o600); err != nil {
		return "", nil, nil, err
	}
	if t.Meta.Customization.Adapter != "" {
		// compose.yaml reads it with env_file, so it must exist before the first start
		if _, err := os.Stat(filepath.Join(dir, EnvFile)); err != nil {
			if err := fsx.WriteFileAtomic(filepath.Join(dir, EnvFile), nil, 0o600); err != nil {
				return "", nil, nil, err
			}
		}
	}
	if err := writeMarker(dir, Marker{ID: id, Image: t.Meta.Image, InstalledAt: m.now().Unix(), InstalledBy: actor}); err != nil {
		return "", nil, nil, err
	}
	_, _ = WriteSpec(dir, t.Meta.Backup) // the backup recipe is optional help, never a reason to fail

	// initial passwords are returned once in the API answer and never
	// written to the job log
	var shown []model.Credential
	for _, e := range t.Meta.Env {
		if e.Show {
			shown = append(shown, model.Credential{Name: e.Name, Value: values[e.Name], Description: e.Description})
		}
	}
	installNotice := t.Meta.Notice
	every := m.Progress
	if every == 0 {
		every = 10 * time.Second
	}
	run := jobs.Sequence(
		// quiet: per-layer progress would be thousands of lines in the job log
		jobs.WithProgress(jobs.Exec(dir, m.Env, m.composeArgs(dir, id, "pull", "--quiet")...), every,
			"Images werden geladen / pulling images"),
		jobs.Exec(dir, m.Env, m.composeArgs(dir, id, "up", "-d", "--quiet-pull")...),
		// gateway: write the nginx file once the app answers; never fails the installation
		func(ctx context.Context, emit func(string)) error {
			if t.Meta.Service != nil || values["WEB_BIND"] == "" || m.Gateway == nil {
				return nil
			}
			bset, err := fsx.NewBackupSet(m.BackupDir, m.now())
			if err != nil {
				emit("Gateway: " + err.Error())
				return nil
			}
			if err := m.gatewayEnable(ctx, t, dir, &onceBackup{set: bset, done: map[string]bool{}}, emit); err != nil {
				emit("Gateway nicht eingerichtet, die App bleibt auf ihrem direkten Port: " + err.Error())
			}
			return nil
		},
		// adaptation to this NAS (single sign-on …): never fails the installation
		func(ctx context.Context, emit func(string)) error {
			if t.Meta.Customization == (Customization{}) {
				return nil
			}
			emit("")
			emit("Anpassung an diese NAS / adapting to this NAS")
			st, err := m.PostRun(ctx, id, PostRunOpts{Fresh: oldMarker == nil}, emit)
			switch {
			case err != nil:
				emit("Anpassung nicht möglich / not possible: " + err.Error())
			case st.SSO == "active":
				installNotice = t.Meta.Customization.NoticeSSO
			}
			if err == nil && st.SSO == "incomplete" {
				emit("Die App läuft; Anpassung unvollständig: " + st.Text + " – später im Katalog „Anpassung erneut ausführen“.")
			}
			return nil
		},
		func(ctx context.Context, emit func(string)) error {
			emit("")
			if sv := t.Meta.Service; sv != nil {
				var ps []string
				for _, p := range sv.Ports {
					ps = append(ps, fmt.Sprintf("%d/%s", p.Port, p.Proto))
				}
				emit(fmt.Sprintf("%s läuft, Ports %s – Portfreigabe in der Fritzbox nötig, wenn Spieler von außen kommen / port forwarding needed for players from outside", t.Meta.Name, strings.Join(ps, ", ")))
			} else {
				emit(fmt.Sprintf("%s läuft: %s://<NAS>:%d%s", t.Meta.Name, t.Meta.WebScheme, t.Meta.WebPort, t.App().WebPath))
			}
			for _, s := range shown {
				emit(s.Name + ": steht in der Antwort der Installation (nicht im Protokoll) / shown in the install answer, not logged")
			}
			if installNotice != "" {
				emit("Hinweis: " + installNotice)
			}
			return nil
		})
	return dir, run, shown, nil
}

// RepairJob starts an installed app again: pulls missing images and runs `up -d`, which also
// creates containers that never came to exist (installation cancelled, image pull failed,
// containers removed by hand). Files and data stay as they are.
func (m *Manager) RepairJob(ctx context.Context, id string) (string, jobs.Runner, error) {
	if !ValidID(id) {
		return "", nil, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	}
	dir := m.Dir(id)
	mk := ReadMarker(dir)
	if mk == nil || mk.Removed {
		return "", nil, model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err != nil {
		return "", nil, model.Errorf(model.KindUnavailable, "%s has no compose.yaml – remove it and install again", id)
	}
	every := m.Progress
	if every == 0 {
		every = 10 * time.Second
	}
	t, terr := m.find(id)
	return dir, jobs.Sequence(
		jobs.WithProgress(jobs.Exec(dir, m.Env, m.composeArgs(dir, id, "pull", "--quiet")...), every,
			"Images werden geladen / pulling images"),
		jobs.Exec(dir, m.Env, m.composeArgs(dir, id, "up", "-d", "--quiet-pull", "--remove-orphans")...),
		// what a cancelled installation may have left out: the gateway entry and the adaptation
		func(ctx context.Context, emit func(string)) error {
			if terr != nil || t.Meta.Service != nil || m.Gateway == nil || !envHas(dir, "WEB_BIND") {
				return nil
			}
			bset, err := fsx.NewBackupSet(m.BackupDir, m.now())
			if err != nil {
				emit("Gateway: " + err.Error())
				return nil
			}
			if err := m.gatewayEnable(ctx, t, dir, &onceBackup{set: bset, done: map[string]bool{}}, emit); err != nil {
				emit("Gateway nicht eingerichtet, die App bleibt auf ihrem direkten Port: " + err.Error())
			}
			return nil
		},
		func(ctx context.Context, emit func(string)) error {
			if terr != nil || t.Meta.Customization == (Customization{}) {
				return nil
			}
			emit("Anpassung an diese NAS / adapting to this NAS")
			if _, err := m.PostRun(ctx, id, PostRunOpts{}, emit); err != nil {
				emit("Anpassung nicht möglich / not possible: " + err.Error())
			}
			return nil
		},
	), nil
}

// envHas reports whether the app's .env sets key to a non-empty value.
func envHas(dir, key string) bool {
	b, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == key && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// Remove stops an app. Without deleteData the folder stays (a later
// install reuses data and secrets); with deleteData confirm must equal the
// app id and the folder is deleted after the containers are gone. With
// removeImage the app's image is deleted at the end, unless another
// container (running or stopped) still uses it.
func (m *Manager) Remove(ctx context.Context, id string, deleteData bool, confirm string, removeImage bool) (string, jobs.Runner, error) {
	if !ValidID(id) {
		return "", nil, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	}
	dir := m.Dir(id)
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", nil, model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	mk := ReadMarker(dir)
	if mk == nil {
		return "", nil, model.Errorf(model.KindDenied, "%s was not created by the catalogue – not touched", dir)
	}
	if deleteData && confirm != id {
		return "", nil, model.Errorf(model.KindInvalid, "type the app id %q to confirm deleting its data", id)
	}
	if !deleteData && mk.Removed {
		return "", nil, model.Errorf(model.KindConflict, "%s is already removed (data kept)", id)
	}
	var steps []jobs.Runner
	if m.Gateway != nil {
		steps = append(steps, func(ctx context.Context, emit func(string)) error {
			if err := m.Gateway.Remove(ctx, id); err != nil {
				emit("Gateway-Eintrag blieb stehen / gateway entry kept: " + err.Error())
			}
			return nil
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err == nil {
		steps = append(steps, jobs.Exec(dir, m.Env, m.composeArgs(dir, id, "down", "--remove-orphans")...))
	}
	if deleteData && m.SSO != nil {
		steps = append(steps, func(ctx context.Context, emit func(string)) error {
			if st := ReadCustomization(dir); st == nil || st.SSO != "active" && st.SSO != "incomplete" {
				return nil
			}
			if err := m.SSO.Remove(ctx, id); err != nil {
				emit("Anmeldedienst-Eintrag blieb stehen / sign-in service entry kept: " + err.Error())
			} else {
				emit("Anmeldedienst-Eintrag entfernt / sign-in service entry removed")
			}
			return nil
		})
	}
	if deleteData {
		steps = append(steps, func(ctx context.Context, emit func(string)) error {
			// check again right before deleting
			if filepath.Dir(dir) != filepath.Clean(m.AppsDir) || ReadMarker(dir) == nil {
				return fmt.Errorf("safety check failed for %s", dir)
			}
			if st, err := os.Lstat(dir); err != nil || st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("safety check failed for %s", dir)
			}
			emit("Lösche / deleting " + dir)
			return os.RemoveAll(dir)
		})
	} else {
		steps = append(steps, func(ctx context.Context, emit func(string)) error {
			mk.Removed, mk.RemovedAt = true, m.now().Unix()
			emit("Daten bleiben erhalten / data kept: " + dir)
			return writeMarker(dir, *mk)
		})
	}
	if removeImage && mk.Image != "" {
		image := mk.Image
		steps = append(steps, func(ctx context.Context, emit func(string)) error {
			if m.RemoveImage == nil {
				emit("Image bleibt / image kept: " + image + " (Docker nicht erreichbar)")
				return nil
			}
			switch err := m.RemoveImage(ctx, image); model.KindOf(err) {
			case "":
				emit("Image gelöscht / image removed: " + image)
			case model.KindBusy, model.KindConflict:
				emit("Image bleibt, ein anderer Container nutzt es / image kept, still in use: " + image)
			case model.KindNotFound:
				emit("Image war schon gelöscht / image already gone: " + image)
			default:
				emit("Image konnte nicht gelöscht werden / could not remove image: " + err.Error())
			}
			return nil // the app itself is removed either way
		})
	}
	return dir, jobs.Sequence(steps...), nil
}
