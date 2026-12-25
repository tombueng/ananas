package mock

// Demo of the storage assistant: the real storageassist.Manager runs against a simulated
// system (lsblk, btrfs, cryptsetup … answer from a small state machine). No real program
// is started.

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/storageassist"
)

var _ priv.StorageAssistBackend = (*Source)(nil)

type mockSA struct {
	once sync.Once
	m    *storageassist.Manager

	mu          sync.Mutex
	partitioned bool
	gptEmpty    bool // storage manager: an empty GPT
	extraParts  int  // storage manager: partitions added with sfdisk --append
	formatted   bool
	open        bool
	crypttabAt  time.Time // when the administrator "adds the line"
	added       bool
	balStart    time.Time
	balDone     bool
	balCancel   bool
	converted   bool // balance finished: RAID1
	selfTest    time.Time
	// demo pace (SetStorageAssistPace changes it for tests)
	crypttabDelay, balLength time.Duration
}

const (
	saVolSize        = 3931983000000
	saVolUsed        = 1370000000000
	saBalLength      = 40 * time.Second
	saCrypttabDemoIn = 12 * time.Second // the demo "edits" the crypttab this long after the container was made
)

// SetStorageAssistPace shortens the demo waits (tests): the time until the
// crypttab line "appears" after the container was opened, and the length of
// the simulated balance.
func (s *Source) SetStorageAssistPace(crypttab, balance time.Duration) {
	m := &s.saMock
	m.mu.Lock()
	m.crypttabDelay, m.balLength = crypttab, balance
	m.mu.Unlock()
}

type saInfo struct {
	fs.FileInfo
	mode fs.FileMode
	size int64
	mod  time.Time
}

func (i saInfo) IsDir() bool        { return false }
func (i saInfo) Mode() fs.FileMode  { return i.mode }
func (i saInfo) Size() int64        { return i.size }
func (i saInfo) ModTime() time.Time { return i.mod }

func (s *Source) saMgr() *storageassist.Manager {
	st := &s.saMock
	st.once.Do(func() {
		c := s.cfg.StorageAssist
		st.m = &storageassist.Manager{
			S: storageassist.Settings{Enabled: c.Enabled, Mount: c.Mount, KeyFile: c.KeyFile, Mapper: c.MapperName,
				Crypttab: c.Crypttab, Transports: c.Transports, MaxBackupAge: time.Duration(c.MaxBackupAgeHours) * time.Hour,
				TraceDir: "/demo/kopia", BackupJobs: []string{"remote"}},
			Run:          st.run,
			Exec:         st.exec,
			Smart:        st.smart,
			EvalSymlinks: func(string) (string, error) { return "/srv/dev-disk-by-uuid-demo", nil },
			ReadFile:     st.readFile,
			Stat:         st.stat,
			PollEvery:    2 * time.Second,
		}
	})
	return st.m
}

func (st *mockSA) readFile(p string) ([]byte, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if strings.HasSuffix(p, "crypttab") {
		t := "# <name> <device> <key> <options>\nsystem UUID=demo-system none luks,discard,initramfs\ndaten UUID=demo-daten /etc/luks-keys/daten.key luks,discard\n"
		if !st.crypttabAt.IsZero() && time.Now().After(st.crypttabAt) {
			t += "daten2 UUID=demo-daten2 /etc/luks-keys/daten.key luks,discard\n"
		}
		return []byte(t), nil
	}
	return []byte("/dev/mapper/daten /srv/dev-disk-by-uuid-demo btrfs rw,relatime 0 0\n"), nil
}

func (st *mockSA) stat(p string) (fs.FileInfo, error) {
	if strings.HasPrefix(p, "/srv/") || strings.HasPrefix(p, "/mnt/") {
		return nil, fs.ErrNotExist // a new mount point does not exist yet
	}
	if strings.HasSuffix(p, ".ok") {
		return saInfo{mode: 0o644, mod: time.Now().Add(-5 * time.Hour)}, nil
	}
	return saInfo{mode: 0o400, size: 64}, nil
}

func (st *mockSA) smart(context.Context, string) (model.SMART, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	ok := true
	s := model.SMART{Available: true, Passed: &ok, PowerOnHours: 3, Model: "Samsung SSD 870 EVO 4TB", Serial: "S6PXNG0R123456E"}
	if !st.selfTest.IsZero() {
		st.finishSelfTest(&s)
	}
	return s, nil
}

func (st *mockSA) finishSelfTest(s *model.SMART) {
	ok := true
	if time.Since(st.selfTest) < 6*time.Second {
		s.SelfTest = &model.SelfTest{Running: true, Remaining: 50}
		return
	}
	s.SelfTest = &model.SelfTest{LastType: "short", LastState: "completed without error", LastOK: &ok}
}

func (st *mockSA) lsblk() string {
	dev := `{"name":"/dev/sdb","type":"disk","size":4000787030016,"model":"Samsung SSD 870 EVO 4TB","serial":"S6PXNG0R123456E","tran":"sata","rm":false,"ro":false,"hotplug":false,"fstype":null,"pttype":null,"partlabel":null,"uuid":null,"mountpoints":[null]}`
	if st.gptEmpty {
		dev = strings.Replace(dev, `"pttype":null`, `"pttype":"gpt"`, 1)
	}
	var kids []string
	if st.partitioned {
		child := `{"name":"/dev/sdb1","type":"part","size":4000000000000,"fstype":null,"partlabel":"daten2","uuid":null,"mountpoints":[null]}`
		if st.formatted {
			crypt := ""
			if st.open {
				crypt = `,"children":[{"name":"/dev/mapper/daten2","type":"crypt","size":3999990000000,"fstype":null,"mountpoints":[null]}]`
			}
			child = `{"name":"/dev/sdb1","type":"part","size":4000000000000,"fstype":"crypto_LUKS","partlabel":"daten2","uuid":"demo-daten2","mountpoints":[null]` + crypt + `}`
		}
		kids = append(kids, child)
	}
	for i := 0; i < st.extraParts; i++ {
		kids = append(kids, fmt.Sprintf(`{"name":"/dev/sdb%d","type":"part","size":1000000000,"fstype":null,"partlabel":"extra","uuid":null,"mountpoints":[null]}`, len(kids)+1))
	}
	if len(kids) > 0 {
		dev = `{"name":"/dev/sdb","type":"disk","size":4000787030016,"model":"Samsung SSD 870 EVO 4TB","serial":"S6PXNG0R123456E","tran":"sata","rm":false,"ro":false,"hotplug":false,"fstype":null,"pttype":"gpt","partlabel":null,"uuid":null,"mountpoints":[null],"children":[` + strings.Join(kids, ",") + `]}`
	}
	sys := `{"name":"/dev/sda","type":"disk","size":4000787030016,"model":"Samsung SSD 870 EVO 4TB","serial":"S6PXNG0R654321A","tran":"sata","rm":false,"ro":false,"hotplug":false,"fstype":null,"pttype":"gpt","partlabel":null,"uuid":null,"mountpoints":[null],"children":[` +
		`{"name":"/dev/sda1","type":"part","size":68719476736,"fstype":"crypto_LUKS","partlabel":"system","uuid":"demo-system","mountpoints":[null],"children":[{"name":"/dev/mapper/system","type":"crypt","size":68702699520,"fstype":"ext4","mountpoints":["/"]}]},` +
		`{"name":"/dev/sda2","type":"part","size":3932000000000,"fstype":"crypto_LUKS","partlabel":"daten","uuid":"demo-daten","mountpoints":[null],"children":[{"name":"/dev/mapper/daten","type":"crypt","size":3931983000000,"fstype":"btrfs","mountpoints":["/srv/dev-disk-by-uuid-demo"]}]}]}`
	return `{"blockdevices":[` + sys + `,` + dev + `]}`
}

// balanceLocked advances the simulated balance and returns its percent.
func (st *mockSA) balanceLocked() (running bool, pct float64) {
	if st.balStart.IsZero() || st.balDone || st.balCancel {
		return false, 0
	}
	length := saBalLength
	if st.balLength > 0 {
		length = st.balLength
	}
	el := time.Since(st.balStart)
	if el >= length {
		st.balDone, st.converted = true, true
		return false, 100
	}
	return true, float64(el) / float64(length) * 100
}

func (st *mockSA) run(_ context.Context, stdin string, name string, args ...string) (string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	switch {
	case strings.HasPrefix(line, "lsblk "):
		return st.lsblk(), nil
	case strings.HasPrefix(line, "wipefs --all /dev/sdb"):
		st.partitioned, st.formatted, st.open, st.gptEmpty, st.extraParts = false, false, false, false, 0
	case strings.HasPrefix(line, "sfdisk ") && strings.Contains(line, "--append"):
		st.extraParts++
	case strings.HasPrefix(line, "sfdisk ") && stdin == "label: gpt\n":
		st.partitioned, st.formatted, st.open, st.gptEmpty, st.extraParts = false, false, false, true, 0
	case strings.HasPrefix(line, "sfdisk "):
		st.partitioned, st.gptEmpty = true, false
	case strings.HasPrefix(line, "cryptsetup luksFormat"):
		st.formatted = true
	case strings.HasPrefix(line, "cryptsetup open"):
		st.open = true
		d := saCrypttabDemoIn
		if st.crypttabDelay > 0 {
			d = st.crypttabDelay
		}
		st.crypttabAt = time.Now().Add(d)
	case strings.HasPrefix(line, "cryptsetup luksDump"):
		return "LUKS header information\nKeyslots:\n  0: luks2\n\tKey: 512 bits\nTokens:\nDigests:\n  0: pbkdf2\n", nil
	case strings.HasPrefix(line, "btrfs filesystem show"):
		out := fmt.Sprintf("Label: 'daten'  uuid: 3b0c6f0e-0000-4000-8000-000000000001\n\tTotal devices %d FS bytes used %d\n\tdevid    1 size %d used 1400000000000 path /dev/mapper/daten\n", 1+b2i(st.added), int64(saVolUsed), int64(saVolSize))
		if st.added {
			out += fmt.Sprintf("\tdevid    2 size 3999990000000 used 1400000000000 path /dev/mapper/daten2\n")
		}
		return out, nil
	case strings.HasPrefix(line, "btrfs filesystem df"):
		st.balanceLocked()
		switch {
		case st.converted:
			return "Data, RAID1: total=1400000000000, used=1370000000000\nSystem, RAID1: total=33554432, used=262144\nMetadata, RAID1: total=6000000000, used=2000000000\n", nil
		case !st.balStart.IsZero():
			return "Data, single: total=700000000000, used=600000000000\nData, RAID1: total=700000000000, used=700000000000\nSystem, RAID1: total=33554432, used=262144\nMetadata, RAID1: total=6000000000, used=2000000000\n", nil
		}
		return "Data, single: total=1400000000000, used=1370000000000\nSystem, DUP: total=33554432, used=262144\nMetadata, DUP: total=6000000000, used=2000000000\n", nil
	case strings.HasPrefix(line, "btrfs device stats"):
		s := "[/dev/mapper/daten].write_io_errs    0\n[/dev/mapper/daten].read_io_errs     0\n[/dev/mapper/daten].flush_io_errs    0\n[/dev/mapper/daten].corruption_errs  0\n[/dev/mapper/daten].generation_errs  0\n"
		if st.added {
			s += "[/dev/mapper/daten2].write_io_errs    0\n[/dev/mapper/daten2].read_io_errs     0\n[/dev/mapper/daten2].flush_io_errs    0\n[/dev/mapper/daten2].corruption_errs  0\n[/dev/mapper/daten2].generation_errs  0\n"
		}
		return s, nil
	case strings.HasPrefix(line, "btrfs device add"):
		st.added = true
	case strings.HasPrefix(line, "btrfs balance status"):
		if run, p := st.balanceLocked(); run {
			return fmt.Sprintf("Balance on '/volume1' is running\n%d out of about 100 chunks balanced (%d considered), %.0f%% left\n", int(p), int(p)+1, 100-p), nil
		}
		return "No balance found on '/volume1'\n", nil
	case strings.HasPrefix(line, "btrfs balance cancel"):
		st.balCancel = true
	case strings.HasPrefix(line, "smartctl -t"):
		st.selfTest = time.Now()
	}
	return "", nil
}

// exec is the simulated `btrfs balance start`: it ends when the demo
// balance is over or was cancelled.
func (st *mockSA) exec(argv ...string) jobs.Runner {
	return func(ctx context.Context, emit func(string)) error {
		emit("$ " + strings.Join(argv, " "))
		st.mu.Lock()
		st.balStart, st.balDone, st.balCancel = time.Now(), false, false
		st.mu.Unlock()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
			st.mu.Lock()
			run, _ := st.balanceLocked()
			cancelled := st.balCancel
			st.mu.Unlock()
			if cancelled {
				return fmt.Errorf("ERROR: error during balancing '/volume1': Operation canceled")
			}
			if !run {
				return nil
			}
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Source) StorageAssistStatus(ctx context.Context) (model.StorageAssistStatus, error) {
	return s.saMgr().Status(ctx), nil
}

func (s *Source) StorageAssistPlan(ctx context.Context, device string) (model.StoragePlan, error) {
	return s.saMgr().Plan(ctx, device)
}

func (s *Source) StorageAssistSmartTest(ctx context.Context, device string) (err error) {
	defer func() { s.audit(ctx, "storage_assist.smart_test", map[string]any{"device": device}, err, "") }()
	return s.saMgr().SmartShort(ctx, device)
}

func (s *Source) StorageAssistPrepare(ctx context.Context, device, confirm string) (err error) {
	defer func() {
		s.audit(ctx, "storage_assist.prepare", map[string]any{"device": device, "confirm": confirm}, err, "")
	}()
	return s.saMgr().Prepare(ctx, device, confirm)
}

func (s *Source) StorageAssistAdd(ctx context.Context, device, confirm string, confirmBackup bool) (err error) {
	defer func() {
		s.audit(ctx, "storage_assist.add", map[string]any{"device": device, "confirm": confirm, "confirm_backup": confirmBackup}, err, "")
	}()
	return s.saMgr().Add(ctx, device, confirm, confirmBackup)
}

func (s *Source) StorageAssistBalance(ctx context.Context, device, confirm string, confirmBackup bool) (ref model.JobRef, err error) {
	defer func() {
		s.audit(ctx, "storage_assist.balance", map[string]any{"device": device, "confirm": confirm, "confirm_backup": confirmBackup}, err, ref.Job)
	}()
	m := s.saMgr()
	run, err := m.BalanceRunner(ctx, device, confirm, confirmBackup)
	if err != nil {
		return model.JobRef{}, err
	}
	ref, err = s.start(ctx, "storage-balance", storageassist.BalanceTitle, "storage-balance", run, device)
	if err == nil {
		m.SetJob(ref.Job)
	}
	return ref, err
}

func (s *Source) StorageAssistCancel(ctx context.Context) (err error) {
	defer func() { s.audit(ctx, "storage_assist.cancel", nil, err, "") }()
	return s.saMgr().Cancel(ctx)
}
