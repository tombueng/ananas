// Package memory manages swap and a small allow-list of kernel memory
// settings: the zram device (zram-generator), one swap file, selected
// vm.* sysctl values and the I/O scheduler of real disks. Reading is cheap;
// every change is planned first (Plan), applied as a job (Apply) and can be
// undone (Revert). Only the root helper runs this code (internal/priv/memory.go),
// and only while [memory] enabled = true.
//
// Everything that touches the system goes through Service: files below Root
// (a test directory in tests), programs through Run and Priv (fakes in tests).
package memory

import (
	"sync"
	"time"

	"nasportal/internal/sysexec"
)

const (
	// MiB is one mebibyte.
	MiB = 1 << 20
	// GiB is one gibibyte.
	GiB = 1 << 30

	// Files the module owns or reads (relative to Root).
	zramConf    = "etc/systemd/zram-generator.conf"
	zramBackup  = "etc/systemd/zram-generator.conf.vor-ananas"
	swapSysctl  = "etc/sysctl.d/90-ananas-swap.conf"
	memSysctl   = "etc/sysctl.d/91-ananas-memory.conf"
	udevRules   = "etc/udev/rules.d/60-ananas-ioscheduler.rules"
	fstabFile   = "etc/fstab"
	fstabBackup = "etc/fstab.vor-ananas"
	fstabMarker = "# nasportal-memory"

	// Limits.
	ZramMaxMiB     = 8192
	ZramMinMiB     = 64
	SwapMinMiB     = 256
	SwapMaxMiB     = 16384
	swapPriority   = 10
	roomReserveMiB = 256 // stays free when the swap content moves into RAM
	spaceReserve   = 5 * GiB
)

// Service reads and changes the memory settings.
type Service struct {
	// Root is "/" (empty means "/"); tests use a directory.
	Root string
	// StateDir is the folder of the root helper; the module uses <StateDir>/memory.
	StateDir string
	// Run starts programs that only read or work on files (findmnt, btrfs, mkswap, fallocate, systemctl).
	Run sysexec.Cmd
	// Priv starts programs that write to /proc/sys, /sys or switch swap. The helper runs in a
	// sandbox with read-only kernel tunables, so these go through a transient unit. nil = Run.
	Priv sysexec.Cmd
	// Statfs returns free (for unprivileged use) and total bytes of the file system of path.
	Statfs func(path string) (free, total uint64, err error)
	// Names maps container ids to names (for the table of swap users); may be nil.
	Names func() map[string]string
	Now   func() time.Time

	mu sync.Mutex
}

// RAM is the memory counters in bytes.
type RAM struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
	Free      uint64 `json:"free"`
	Cached    uint64 `json:"cached"`
	Buffers   uint64 `json:"buffers"`
	SwapTotal uint64 `json:"swap_total"`
	SwapFree  uint64 `json:"swap_free"`
}

// SwapDev is one active swap area.
type SwapDev struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"` // zram, file, partition
	Size     uint64 `json:"size"`
	Used     uint64 `json:"used"`
	Priority int    `json:"priority"`
}

// Zram is the state of the compressed RAM swap.
type Zram struct {
	// Supported: zram-generator is installed or already configured.
	Supported bool    `json:"supported"`
	Present   bool    `json:"present"` // /sys/block/zram0 exists
	Active    bool    `json:"active"`  // in use as swap
	Disksize  uint64  `json:"disksize"`
	Orig      uint64  `json:"orig"`      // uncompressed data
	Compr     uint64  `json:"compr"`     // compressed data
	MemUsed   uint64  `json:"mem_used"`  // RAM really used
	Ratio     float64 `json:"ratio"`     // orig / compr (0 = nothing stored)
	Algorithm string  `json:"algorithm"` // active
	// Algorithms the kernel offers; AlgorithmsKnown is false when zram0 does not exist and the list is a guess.
	Algorithms      []string `json:"algorithms"`
	AlgorithmsKnown bool     `json:"algorithms_known"`
	// Configuration file: the size expression as written (min(ram / 2, 4096)) and the algorithm.
	ConfigExists    bool   `json:"config_exists"`
	ConfigSize      string `json:"config_size"`
	ConfigAlgorithm string `json:"config_algorithm"`
	ConfigMiB       int    `json:"config_mib"` // plain MiB when the expression is a number, else 0
	MaxMiB          int    `json:"max_mib"`
}

// SwapFile is the one swap file the module manages.
type SwapFile struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"` // when not supported
	FS        string `json:"fs"`
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	Size      uint64 `json:"size"`
	Active    bool   `json:"active"`
	Used      uint64 `json:"used"`
	Priority  int    `json:"priority"`
	InFstab   bool   `json:"in_fstab"`
	Free      uint64 `json:"free"`    // free space of the file system
	Total     uint64 `json:"total"`   // size of the file system
	Reserve   uint64 `json:"reserve"` // stays free
	MinMiB    int    `json:"min_mib"`
	MaxMiB    int    `json:"max_mib"`
}

// Sysctl is one allowed kernel value.
type Sysctl struct {
	Key       string `json:"key"`
	Value     int64  `json:"value"`
	Persisted *int64 `json:"persisted,omitempty"` // value that is written for the next boot
	Default   int64  `json:"default"`
	Min       int64  `json:"min"`
	Max       int64  `json:"max"`
	Step      int64  `json:"step"`
	Unit      string `json:"unit,omitempty"`
	Enum      bool   `json:"enum,omitempty"`
	Warn      bool   `json:"warn,omitempty"` // a risky value shows a warning
	Changed   bool   `json:"changed"`        // differs from the default
}

// Scheduler is the I/O scheduler of one disk.
type Scheduler struct {
	Device     string   `json:"device"`
	Current    string   `json:"current"`
	Options    []string `json:"options"`
	Persisted  string   `json:"persisted,omitempty"`
	Rotational bool     `json:"rotational"`
	Default    string   `json:"default,omitempty"` // known original, when the portal changed it
}

// SwapProc is a process that has pages in swap.
type SwapProc struct {
	PID       int    `json:"pid"`
	Name      string `json:"name"`
	Swap      uint64 `json:"swap"`
	Container string `json:"container,omitempty"`
	Unit      string `json:"unit,omitempty"`
}

// RevertInfo describes the change that "undo" would take back.
type RevertInfo struct {
	Title string `json:"title"`
	Time  int64  `json:"time"`
	User  string `json:"user"`
}

// Status is everything the page shows.
type Status struct {
	Enabled    bool        `json:"enabled"`
	RAM        RAM         `json:"ram"`
	Swaps      []SwapDev   `json:"swaps"`
	Zram       Zram        `json:"zram"`
	SwapFile   SwapFile    `json:"swapfile"`
	Sysctl     []Sysctl    `json:"sysctl"`
	Schedulers []Scheduler `json:"schedulers"`
	Top        []SwapProc  `json:"top"`
	Revert     *RevertInfo `json:"revert,omitempty"`
}

// ZramChange: Mode "" keeps the size, "off" switches zram off, "mib" sets Value MiB,
// "percent" sets Value percent of the RAM (capped at 8 GiB). Algorithm "" keeps it.
type ZramChange struct {
	Mode      string `json:"mode,omitempty"`
	Value     int    `json:"value,omitempty"`
	Algorithm string `json:"algorithm,omitempty"`
}

// SwapChange: SizeMiB 0 removes the swap file.
type SwapChange struct {
	SizeMiB int `json:"size_mib"`
}

// Request is one change of several parts. Every part is optional.
type Request struct {
	Zram           *ZramChange       `json:"zram,omitempty"`
	Swapfile       *SwapChange       `json:"swapfile,omitempty"`
	Sysctl         map[string]int64  `json:"sysctl,omitempty"`
	SysctlReset    []string          `json:"sysctl_reset,omitempty"`
	Scheduler      map[string]string `json:"scheduler,omitempty"`
	SchedulerReset []string          `json:"scheduler_reset,omitempty"`
}

// Finding is a note or a reason why a change is refused; the page translates Code.
type Finding struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Step is one thing the change does.
type Step struct {
	Kind string         `json:"kind"` // zram, swapfile, sysctl, scheduler
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Plan is the dry run of a Request. Confirm is the text that Apply wants back.
type Plan struct {
	Title    string    `json:"title"`
	Confirm  string    `json:"confirm"`
	Steps    []Step    `json:"steps"`
	Warnings []Finding `json:"warnings"`
	Blockers []Finding `json:"blockers"`
	OK       bool      `json:"ok"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) priv() sysexec.Cmd {
	if s.Priv != nil {
		return s.Priv
	}
	return s.Run
}
