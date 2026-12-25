package files

import "testing"

func TestPlacesOff(t *testing.T) {
	mi := []byte(`24 1 0:30 /@root / rw,relatime - btrfs /dev/mapper/system rw,subvol=/@root
30 24 0:30 /@snapshots /.snapshots rw - btrfs /dev/mapper/system rw,subvol=/@snapshots
41 24 0:45 / /srv/dev-disk-by-uuid-bb83 rw - btrfs /dev/mapper/daten rw
42 24 0:45 /Backup-Remote/kopia-nas2 /srv/sftp/nas2-backup/kopia rw - btrfs /dev/mapper/daten rw
43 24 8:1 / /boot/efi rw - vfat /dev/sda1 rw
44 24 0:50 / /mnt/Sicherung\040WD rw - ext4 /dev/sdc1 rw
45 24 0:51 / /proc rw - proc proc rw
46 24 0:52 / /var/lib/docker/overlay2/x rw - overlay overlay rw
47 24 0:53 / /mnt/daten rw - ext4 /dev/sdd1 rw
`)
	o := PlacesOff(mi, map[string]string{"volume1": "/srv/dev-disk-by-uuid-bb83"}, func(n string) bool { return n == "daten" })
	want := map[string]string{"System": "/", "volume1": "/srv/dev-disk-by-uuid-bb83", "Sicherung WD": "/mnt/Sicherung WD", "daten (2)": "/mnt/daten"}
	if len(o) != len(want) {
		t.Fatalf("%+v", o)
	}
	for n, p := range want {
		if o[n].Path != p || !o[n].LocalOnly {
			t.Errorf("%s: %+v", n, o[n])
		}
	}
}

func TestIsAdmin(t *testing.T) {
	g := []byte("administrators:x:1101:alice,carol\nusers:x:100:\nsudo:x:27:alice\n")
	if !IsAdmin(g, Account{Name: "alice"}, []string{"administrators", "sudo"}) || IsAdmin(g, Account{Name: "Bob", Groups: []uint32{100}}, []string{"administrators", "sudo"}) {
		t.Error("admin")
	}
	if !IsAdmin(g, Account{Name: "x", Groups: []uint32{27}}, []string{"sudo"}) {
		t.Error("per gid")
	}
}

func TestDockerPlaces(t *testing.T) {
	ja := func(string) bool { return true }
	o := DockerPlaces([]byte(`{"data-root": "/srv/x/_docker-data"}`), ja, func(string) bool { return false })
	if o["Docker-Projekte"].Path != "/opt" || o["Docker-Daten"].Path != "/srv/x/_docker-data" || !o["Docker-Daten"].LocalOnly {
		t.Errorf("%+v", o)
	}
	o = DockerPlaces(nil, func(p string) bool { return p == "/opt" }, func(n string) bool { return n == "Docker-Projekte" })
	if len(o) != 0 {
		t.Errorf("nichts zu tun: %+v", o)
	}
}
