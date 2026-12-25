package stacks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func TestDiscoverAndCommands(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "docker")
	for _, s := range []string{"paperless", "immich", "leer"} {
		os.MkdirAll(filepath.Join(root, s), 0o755)
	}
	os.WriteFile(filepath.Join(root, "paperless", "docker-compose.yml"), []byte("services: {}"), 0o644)
	os.WriteFile(filepath.Join(root, "immich", "compose.yaml"), []byte("services: {}"), 0o644)
	outside := filepath.Join(dir, "outside")
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "compose.yaml"), nil, 0o644)
	os.Symlink(outside, filepath.Join(root, "evil"))

	st := Discover([]string{root, filepath.Join(dir, "missing")})
	if len(st) != 2 || st[0].Name != "immich" || st[1].File != "docker-compose.yml" {
		t.Fatalf("%+v", st)
	}
	if _, err := Find([]string{root}, "evil"); model.KindOf(err) != model.KindNotFound {
		t.Fatal("symlink outside root must not be a stack")
	}
	if _, err := Find([]string{root}, "../x"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("bad name accepted")
	}
	cmds := Commands([]string{"docker", "compose"}, st[1], "update")
	if len(cmds) != 2 || strings.Join(cmds[1], " ") != "docker compose -f "+filepath.Join(root, "paperless", "docker-compose.yml")+" --project-directory "+filepath.Join(root, "paperless")+" up -d" {
		t.Fatalf("%v", cmds)
	}
	if _, err := Runner(st[0], "rm"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("unknown action")
	}
	stacks, loose := Attach(st, []model.Container{{Name: "immich_server", WorkDir: st[0].Dir, State: "running"},
		{Name: "paperless-webserver-1", Project: "paperless"}, {Name: "brotherscan"}})
	if len(stacks[0].Containers) != 1 || stacks[0].Running != 1 || len(stacks[1].Containers) != 1 || len(loose) != 1 {
		t.Fatalf("attach: %+v %+v", stacks, loose)
	}
}

// A container started in /volume1/docker/x (a link) belongs to the stack Discover
// found under the resolved path.
func TestAttachMitSymlink(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "echt", "x")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "volume1")
	if err := os.Symlink(filepath.Join(root, "echt"), link); err != nil {
		t.Fatal(err)
	}
	st := []model.Stack{{Name: "x", Dir: real}}
	st, loose := Attach(st, []model.Container{{Name: "x-x-1", Project: "x", WorkDir: filepath.Join(link, "x"), State: "running"}})
	if len(loose) != 0 || len(st[0].Containers) != 1 || st[0].Running != 1 {
		t.Fatalf("%+v %+v", st, loose)
	}
}
