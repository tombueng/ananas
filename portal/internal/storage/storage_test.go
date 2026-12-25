package storage

import "testing"

func TestParseMounts(t *testing.T) {
	data := []byte(`sysfs /sys sysfs rw 0 0
/dev/mapper/root / ext4 rw,relatime 0 0
/dev/sda1 /boot/efi vfat rw 0 0
/dev/mapper/data /srv/dev-disk-by-uuid-1234 btrfs rw,subvol=/ 0 0
/dev/mapper/data /srv/dev-disk-by-uuid-1234/@photos btrfs rw,subvol=/@photos 0 0
/dev/mapper/data /export/My\040Share btrfs rw 0 0
overlay /var/lib/docker/overlay2/x/merged overlay rw 0 0
/dev/mapper/root /var/lib/docker/volumes ext4 rw 0 0
tmpfs /run tmpfs rw 0 0
`)
	m := ParseMounts(data)
	if len(m) != 3 {
		t.Fatalf("got %d mounts: %+v", len(m), m)
	}
	if m[0].Point != "/" || m[1].Point != "/boot/efi" || m[2].Point != "/export/My Share" {
		t.Fatalf("unexpected: %+v", m)
	}
}

func TestValidDevice(t *testing.T) {
	for _, d := range []string{"/dev/sda", "/dev/sdb", "/dev/nvme0n1"} {
		if !ValidDevice(d) {
			t.Errorf("%s rejected", d)
		}
	}
	for _, d := range []string{"/dev/sda1", "sda", "/dev/../etc/passwd", "/dev/sda;reboot", "-a", "/dev/nvme0n1p1"} {
		if ValidDevice(d) {
			t.Errorf("%s accepted", d)
		}
	}
}

func TestParseBtrfsUsage(t *testing.T) {
	out := []byte(`Overall:
    Device size:		     4000785104896
    Device allocated:		      1130224205824
    Device unallocated:		     2870560899072
    Device missing:		                 0
    Device slack:		                 0
    Used:			      1050321346560
    Free (estimated):		     2933140959232	(min: 1497860509696)
    Free (statfs, df):		     2933139910656
    Data ratio:			              1.00
    Metadata ratio:		              2.00
    Global reserve:		         536870912	(used: 0)
    Multiple profiles:		                no

Data,single: Size:1112980422656, Used:1050400000000 (94.37%)
   /dev/mapper/data	1112980422656
`)
	b, err := ParseBtrfsUsage(out)
	if err != nil {
		t.Fatal(err)
	}
	if b.DeviceSize != 4000785104896 || b.Used != 1050321346560 || b.FreeEstimated != 2933140959232 || b.MetadataRatio != 2 || b.DataRatio != 1 {
		t.Fatalf("parsed: %+v", b)
	}
	if _, err := ParseBtrfsUsage([]byte("ERROR: not a btrfs filesystem")); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseSmartctl(t *testing.T) {
	ssd := []byte(`{"smartctl":{"exit_status":0},"model_name":"Samsung SSD 870 EVO 4TB","serial_number":"S6BCNX0T","firmware_version":"SVT02B6Q",
"smart_status":{"passed":true},"temperature":{"current":33},"power_on_time":{"hours":8421},"power_cycle_count":57,
"ata_smart_attributes":{"table":[{"id":5,"name":"Reallocated_Sector_Ct","value":100,"raw":{"value":0}},
{"id":177,"name":"Wear_Leveling_Count","value":97,"raw":{"value":31}},{"id":197,"name":"Current_Pending_Sector","value":100,"raw":{"value":2}}]}}`)
	s := ParseSmartctl(ssd, 0)
	if !s.Available || s.Passed == nil || !*s.Passed || *s.Temp != 33 || s.PowerOnHours != 8421 || s.Pending != 2 || *s.WearUsedPercent != 3 {
		t.Fatalf("ssd: %+v", s)
	}
	if s := ParseSmartctl(ssd, 8); *s.Passed {
		t.Fatal("exit bit 3 (failing) must report not passed")
	}
	standby := []byte(`{"smartctl":{"exit_status":2,"messages":[{"string":"Device is in STANDBY mode, exit(2)","severity":"information"}]}}`)
	if s := ParseSmartctl(standby, 2); !s.Standby || s.Available || s.Error != "" {
		t.Fatalf("standby: %+v", s)
	}
	nvme := []byte(`{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"percentage_used":4,"media_errors":0,"temperature":41}}`)
	if s := ParseSmartctl(nvme, 0); *s.WearUsedPercent != 4 || *s.Temp != 41 {
		t.Fatalf("nvme: %+v", s)
	}
	if s := ParseSmartctl([]byte("garbage"), 1); s.Error == "" {
		t.Fatal("garbage accepted")
	}
}

func TestSelfTestAndScrub(t *testing.T) {
	j := []byte(`{"smart_status":{"passed":true},"ata_smart_data":{"self_test":{"status":{"value":249,"string":"in progress, 90% remaining","remaining_percent":90}}},
"ata_smart_self_test_log":{"standard":{"table":[{"type":{"string":"Short offline"},"status":{"string":"Completed without error","passed":true},"lifetime_hours":8420}]}}}`)
	s := ParseSmartctl(j, 0)
	if s.SelfTest == nil || !s.SelfTest.Running || s.SelfTest.Remaining != 90 || s.SelfTest.LastType != "Short offline" || !*s.SelfTest.LastOK || s.SelfTest.LastHours != 8420 {
		t.Fatalf("%+v", s.SelfTest)
	}
	st := ParseScrubStatus("/volume1", "UUID: x\nScrub started:    Sat Nov 28 10:00:01 2026\nStatus:           running\nDuration:         0:05:12\nTotal to scrub:   1.21TiB\nBytes scrubbed:   150.00GiB  (12.10%)\nError summary:    no errors found\n")
	if !st.Running || st.Progress != "150.00GiB  (12.10%)" || st.Errors != "no errors found" || st.Duration != "0:05:12" {
		t.Fatalf("%+v", st)
	}
	if st := ParseScrubStatus("/", "UUID: x\n\tno stats available\n"); st.Status != "none" {
		t.Fatalf("%+v", st)
	}
	if SmartTest(nil, nil, "/dev/sda1", "short") == nil || SmartTest(nil, nil, "/dev/sda", "conveyance") == nil {
		t.Fatal("validation")
	}
}
