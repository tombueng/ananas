package server

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStorageManagerOffByDefault(t *testing.T) {
	c, _ := newRaidServer(t, false)
	for _, p := range []string{"/disks", "/disk-plan?op=wipe&device=/dev/sdb", "/volume-plan?profile=single&devices=/dev/sdb&label=neu&mount=/srv/neu",
		"/replace-plan?device=/dev/sdb", "/shrink-plan?remove=/dev/mapper/daten2"} {
		if r, _ := c.do("GET", "/api/storage-assistant"+p, "", nil); r.StatusCode != 401 {
			t.Errorf("%s without session: %d", p, r.StatusCode)
		}
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	for _, p := range []string{"/disks", "/disk-plan?op=wipe&device=/dev/sdb", "/volume-plan?profile=single&devices=/dev/sdb&label=neu&mount=/srv/neu",
		"/replace-plan?device=/dev/sdb", "/shrink-plan?remove=/dev/mapper/daten2"} {
		if r, _ := c.do("GET", "/api/storage-assistant"+p, "", nil); r.StatusCode != 503 {
			t.Errorf("%s while off: %d", p, r.StatusCode)
		}
	}
	body := `{"op":"wipe","device":"/dev/sdb","devices":["/dev/sdb"],"profile":"single","label":"neu","mount":"/srv/neu","remove":"/dev/mapper/daten2","confirm":"/dev/sdb S6PXNG0R123456E","confirm_backup":true}`
	for _, p := range []string{"disk-op", "volume-create", "replace-prepare", "replace", "shrink"} {
		if r, _ := c.do("POST", "/api/storage-assistant/"+p, body, h); r.StatusCode != 503 {
			t.Errorf("%s while off: %d", p, r.StatusCode)
		}
		if r, _ := c.do("POST", "/api/storage-assistant/"+p, body, nil); r.StatusCode != 403 {
			t.Errorf("%s without csrf: %d", p, r.StatusCode)
		}
	}
}

func TestStorageManagerFlow(t *testing.T) {
	c, _ := newRaidServer(t, true)
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	const conf = "/dev/sdb S6PXNG0R123456E"

	r, m := c.do("GET", "/api/storage-assistant/disks", "", nil)
	if r.StatusCode != 200 || m["enabled"] != true {
		t.Fatalf("disks: %d %v", r.StatusCode, m)
	}
	disks := m["disks"].([]any)
	if len(disks) != 2 {
		t.Fatalf("disks: %v", disks)
	}
	sys := disks[0].(map[string]any)
	free := disks[1].(map[string]any)
	if sys["path"] != "/dev/sda" || sys["locked"] != true || sys["role"] != "system" || free["locked"] != false || free["role"] != "free" {
		t.Fatalf("roles: %v / %v", sys, free)
	}
	if _, p := c.do("GET", "/api/storage-assistant/disk-plan?op=gpt&device=/dev/sda", "", nil); p["allowed"] != false {
		t.Errorf("system disk plan: %v", p)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/disk-op", `{"op":"gpt","device":"/dev/sda","confirm":"/dev/sda S6PXNG0R654321A"}`, h); r.StatusCode != 409 {
		t.Errorf("system disk op: %d", r.StatusCode)
	}
	if r, _ := c.do("GET", "/api/storage-assistant/disk-plan?op=gpt&device=/dev/sdb;reboot", "", nil); r.StatusCode != 400 {
		t.Errorf("injection: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/disk-op", `{"op":"gpt","device":"/dev/sdb","confirm":"/dev/sdb nope"}`, h); r.StatusCode != 400 {
		t.Errorf("wrong serial: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/disk-op", `{"op":"gpt","device":"/dev/sdb","confirm":"`+conf+`","x":1}`, h); r.StatusCode != 400 {
		t.Errorf("unknown field: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/disk-op", `{"op":"gpt","device":"/dev/sdb","confirm":"`+conf+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("gpt: %d", r.StatusCode)
	}
	r, pl := c.do("GET", "/api/storage-assistant/disk-plan?op=partition&device=/dev/sdb&part_type=linux&name=data&size_mib=1024", "", nil)
	if r.StatusCode != 200 || pl["allowed"] != true || !strings.Contains(fmt.Sprint(pl["steps"]), "size=1024MiB") {
		t.Fatalf("partition plan: %d %v", r.StatusCode, pl)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/disk-op", `{"op":"partition","device":"/dev/sdb","part_type":"linux","name":"data","size_mib":1024,"confirm":"`+conf+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("partition: %d", r.StatusCode)
	}
	if _, p := c.do("GET", "/api/storage-assistant/disk-plan?op=wipe&device=/dev/sdb", "", nil); p["allowed"] != true {
		t.Fatalf("wipe plan: %v", p)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/disk-op", `{"op":"wipe","device":"/dev/sdb","confirm":"`+conf+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("wipe: %d", r.StatusCode)
	}
	q := "/api/storage-assistant/volume-plan?profile=single&devices=/dev/sdb&label=neu&mount=/srv/neu"
	r, vp := c.do("GET", q, "", nil)
	if r.StatusCode != 200 || vp["allowed"] != true || vp["confirm"] != conf || len(vp["proposals"].([]any)) != 1 {
		t.Fatalf("volume plan: %d %v", r.StatusCode, vp)
	}
	if _, p := c.do("GET", "/api/storage-assistant/volume-plan?profile=raid1&devices=/dev/sdb&label=neu&mount=/srv/neu", "", nil); p["allowed"] != false {
		t.Errorf("raid1 with one disk: %v", p)
	}
	if r, _ := c.do("GET", "/api/storage-assistant/volume-plan?profile=single&devices=/dev/sdb&label=neu&mount=/etc", "", nil); r.StatusCode != 400 {
		t.Errorf("bad mount: %d", r.StatusCode)
	}
	vbody := `{"profile":"single","devices":["/dev/sdb"],"label":"neu","mount":"/srv/neu","confirm":"`
	if r, _ := c.do("POST", "/api/storage-assistant/volume-create", vbody+`/dev/sdb nope"}`, h); r.StatusCode != 400 {
		t.Errorf("volume wrong confirm: %d", r.StatusCode)
	}
	r, ref := c.do("POST", "/api/storage-assistant/volume-create", vbody+conf+`"}`, h)
	if r.StatusCode != 200 || ref["job"] == nil {
		t.Fatalf("volume: %d %v", r.StatusCode, ref)
	}
	deadline := time.Now().Add(10 * time.Second)
	state := ""
	for time.Now().Before(deadline) {
		_, j := c.do("GET", "/api/jobs/"+ref["job"].(string), "", nil)
		state, _ = j["job"].(map[string]any)["state"].(string)
		if state != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if state != "ok" {
		_, j := c.do("GET", "/api/jobs/"+ref["job"].(string), "", nil)
		t.Fatalf("volume job: %v", j)
	}
	if _, p := c.do("GET", "/api/storage-assistant/replace-plan?device=/dev/sdb", "", nil); p["allowed"] != false || !strings.Contains(fmt.Sprint(p["blockers"]), "not_degraded") {
		t.Errorf("replace plan: %v", p)
	}
	if _, p := c.do("GET", "/api/storage-assistant/shrink-plan?remove=/dev/mapper/daten", "", nil); p["allowed"] != false || !strings.Contains(fmt.Sprint(p["blockers"]), "single_device") {
		t.Errorf("shrink plan: %v", p)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/shrink", `{"remove":"/dev/mapper/daten","confirm":"/dev/sda S6PXNG0R654321A","confirm_backup":true}`, h); r.StatusCode != 409 {
		t.Errorf("shrink: %d", r.StatusCode)
	}
	_, a := c.do("GET", "/api/audit?lines=100", "", nil)
	raw := fmt.Sprint(a["entries"])
	for _, want := range []string{"storage_manager.disk_op", "storage_manager.volume_create", "storage_manager.shrink"} {
		if !strings.Contains(raw, want) {
			t.Errorf("audit lacks %s", want)
		}
	}
}
