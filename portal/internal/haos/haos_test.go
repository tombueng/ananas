package haos

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func TestDomainXML(t *testing.T) {
	p := model.HAOSParams{Name: "ha<&>", MemoryMB: 4096, CPUs: 3, Bridge: "br0", Version: "15.2"}
	x := DomainXML(p, "/data/vm/a&b.qcow2")
	var v struct {
		Name string `xml:"name"`
		Mem  int    `xml:"memory"`
		CPU  int    `xml:"vcpu"`
		Src  struct {
			Bridge string `xml:"bridge,attr"`
		} `xml:"devices>interface>source"`
		Disk struct {
			File string `xml:"file,attr"`
		} `xml:"devices>disk>source"`
		VNC struct {
			Listen string `xml:"listen,attr"`
		} `xml:"devices>graphics"`
	}
	if err := xml.Unmarshal([]byte(x), &v); err != nil {
		t.Fatalf("not valid XML: %v\n%s", err, x)
	}
	if v.Name != "ha<&>" || v.Mem != 4096 || v.CPU != 3 || v.Src.Bridge != "br0" || v.Disk.File != "/data/vm/a&b.qcow2" || v.VNC.Listen != "127.0.0.1" {
		t.Errorf("unexpected domain: %+v", v)
	}
}

func TestValidParams(t *testing.T) {
	ok := model.HAOSParams{Name: "homeassistant", MemoryMB: 2048, CPUs: 2, Bridge: "br0"}
	if err := ValidParams(ok, []string{"br0"}); err != nil {
		t.Fatal(err)
	}
	bad := []model.HAOSParams{
		{Name: "x y", MemoryMB: 2048, CPUs: 2, Bridge: "br0"},
		{Name: "a", MemoryMB: 100, CPUs: 2, Bridge: "br0"},
		{Name: "a", MemoryMB: 2048, CPUs: 0, Bridge: "br0"},
		{Name: "a", MemoryMB: 2048, CPUs: 2, Bridge: "eth9"},
		{Name: "a", MemoryMB: 2048, CPUs: 2, Bridge: "br0;rm", Version: ""},
		{Name: "a", MemoryMB: 2048, CPUs: 2, Bridge: "br0", Version: "../../x"},
	}
	for i, b := range bad {
		if ValidParams(b, []string{"br0"}) == nil {
			t.Errorf("case %d accepted: %+v", i, b)
		}
	}
}

func TestLatest(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"15.2","assets":[{"name":"haos_generic-x86-64-15.2.img.xz","browser_download_url":"x"},` +
			`{"name":"haos_ova-15.2.qcow2.xz","browser_download_url":"https://github.com/a/b","digest":"sha256:` + sum + `"}]}`))
	}))
	defer srv.Close()
	rel, err := Client{HTTP: srv.Client(), API: srv.URL}.Latest(context.Background())
	if err != nil || rel.Version != "15.2" || rel.URL != "https://github.com/a/b" || rel.SHA256 != sum {
		t.Fatalf("%+v %v", rel, err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v1;x","assets":[]}`))
	}))
	defer bad.Close()
	if _, err := (Client{HTTP: bad.Client(), API: bad.URL}).Latest(context.Background()); err == nil {
		t.Error("an odd release name must be refused")
	}
}

func TestDownloadRefusesForeignHost(t *testing.T) {
	for _, u := range []string{"http://github.com/x", "https://evil.example/x", "https://github.com.evil.example/x", "file:///etc/passwd"} {
		if _, err := (Client{}).Download(context.Background(), u, filepath.Join(t.TempDir(), "x"), func(string) {}); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

func TestBridges(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"br0", "docker0", "br-0123456789ab", "virbr0", "eth0"} {
		os.MkdirAll(filepath.Join(d, n), 0o755)
		if n != "eth0" {
			os.MkdirAll(filepath.Join(d, n, "bridge"), 0o755)
		}
	}
	if got := Bridges(d); len(got) != 1 || got[0] != "br0" {
		t.Errorf("got %v", got)
	}
}
