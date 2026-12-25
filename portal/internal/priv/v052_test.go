package priv

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

// Hint 1 of the review: besides the primary group the helper checks the
// UID of the web service account.
func TestPeerUIDChecked(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(t.TempDir(), "jobs")
	for _, tc := range []struct {
		uid  int
		want bool
	}{{os.Getuid() + 1, false}, {os.Getuid(), true}, {-1, true}} {
		dir := t.TempDir()
		sock := filepath.Join(dir, "h.sock")
		ln, _, err := Listen(sock, "")
		if err != nil {
			t.Fatal(err)
		}
		go (&Server{Backend: NewDirect(cfg), AllowGID: os.Getgid(), AllowUID: tc.uid}).Serve(ln)
		_, err = Client{Socket: sock}.AccountStatus(context.Background(), "nobody")
		ln.Close()
		if os.Getuid() == 0 {
			continue // root is always allowed
		}
		// allowed = the request reached the backend (which may fail for other reasons)
		if allowed := model.KindOf(err) != model.KindDenied; allowed != tc.want {
			t.Errorf("uid %d: err=%v, want allowed=%v", tc.uid, err, tc.want)
		}
	}
}
