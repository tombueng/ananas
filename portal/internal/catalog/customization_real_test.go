package catalog

// Real containers (opt in: KATALOG_ECHT=vikunja,gotify,grafana go test -run Echt -v).
// The app is installed from its template into a throw-away folder, adapted
// against a dummy discovery server and removed again with its data.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/catalog"
)

func TestRealContainer(t *testing.T) {
	want := os.Getenv("KATALOG_ECHT")
	if want == "" {
		t.Skip("KATALOG_ECHT not set")
	}
	checks := map[string]func(t *testing.T, m *Manager, st *CustomizationState){
		"vikunja": func(t *testing.T, m *Manager, st *CustomizationState) {
			if !st.RegistrationOff || !st.LocalOff {
				t.Fatalf("%+v", st)
			}
		},
		"gotify":     func(t *testing.T, m *Manager, st *CustomizationState) {},
		"grafana":    func(t *testing.T, m *Manager, st *CustomizationState) {},
		"mealie":     func(t *testing.T, m *Manager, st *CustomizationState) {},
		"readeck":    func(t *testing.T, m *Manager, st *CustomizationState) {},
		"linkwarden": func(t *testing.T, m *Manager, st *CustomizationState) {},
	}
	for _, id := range strings.Split(want, ",") {
		id := id
		t.Run(id, func(t *testing.T) {
			wd, _ := os.Getwd()
			base := filepath.Join(wd, "..", "..", "run", "kat-echt")
			apps := filepath.Join(base, "apps")
			os.MkdirAll(apps, 0o755)
			m := &Manager{Templates: catalog.Files, AppsDir: apps, Root: "/", BackupDir: filepath.Join(base, "backup"),
				Host: DefaultHost("/"), Compose: []string{"docker", "compose"}, Env: os.Environ(),
				SSO:  &fakeSSO{issuer: "http://sso.test:20500", secret: "EchtesGeheimnisFuerDenTest0123456789ab"},
				Wait: 120 * time.Second, Poll: 2 * time.Second,
				// the data folders belong to the user of the image (grafana 472): root would do it
				Chown: func(p string, uid, gid int) error {
					return exec.Command("sudo", "-n", "chown", fmt.Sprintf("%d:%d", uid, gid), p).Run()
				}}
			ctx := context.Background()
			dir, run, _, err := m.InstallWithCredentials(ctx, id, true, "test")
			if err != nil {
				t.Fatal(err)
			}
			_ = dir
			t.Cleanup(func() {
				_, rm, err := m.Remove(ctx, id, true, id, false)
				if err == nil {
					rm(ctx, func(s string) { t.Log(s) })
				}
				exec.Command("sudo", "-n", "rm", "-rf", filepath.Join(apps, id)).Run()
			})
			if err := run(ctx, func(s string) { t.Log(s) }); err != nil {
				t.Fatal(err)
			}
			st := ReadCustomization(m.Dir(id))
			if st == nil || st.SSO != "active" {
				t.Fatalf("state after install: %+v", st)
			}
			checks[id](t, m, st)
			// the second run changes nothing
			st2, err := m.PostRun(ctx, id, PostRunOpts{}, func(s string) { t.Log(s) })
			if err != nil || st2.SSO != "active" {
				t.Fatalf("%v %+v", err, st2)
			}
			for _, s := range st2.Steps {
				if s.Name == "Einstellungen" && s.Status != "already" {
					t.Fatalf("second run changed settings: %+v", st2.Steps)
				}
			}
		})
	}
}
