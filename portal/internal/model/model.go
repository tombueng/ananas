// Package model holds the JSON types shared by the API, the root helper and
// the mock backend.
package model

import (
	"errors"
	"fmt"
)

// ---- live metrics ----

// NetRate is a throughput in bytes per second.
type NetRate struct {
	RX float64 `json:"rx"`
	TX float64 `json:"tx"`
}

// Sample is one 2-second measurement pushed over SSE and kept for sparklines.
type Sample struct {
	T        int64              `json:"t"`
	CPU      float64            `json:"cpu"`
	MemUsed  uint64             `json:"mem_used"`
	MemTotal uint64             `json:"mem_total"`
	Load     [3]float64         `json:"load"`
	Uptime   float64            `json:"uptime"`
	Net      map[string]NetRate `json:"net"`
}

type Memory struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
	Buffers   uint64 `json:"buffers"`
	Cached    uint64 `json:"cached"`
	SwapTotal uint64 `json:"swap_total"`
	SwapUsed  uint64 `json:"swap_used"`
}

type Interface struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	SpeedMbps int      `json:"speed_mbps"`
	MAC       string   `json:"mac"`
	Addrs     []string `json:"addrs"`
	RXBytes   uint64   `json:"rx_bytes"`
	TXBytes   uint64   `json:"tx_bytes"`
	RX        float64  `json:"rx"`
	TX        float64  `json:"tx"`
}

type SystemInfo struct {
	Hostname   string      `json:"hostname"`
	OS         string      `json:"os"`
	Kernel     string      `json:"kernel"`
	Arch       string      `json:"arch"`
	CPUModel   string      `json:"cpu_model"`
	Cores      int         `json:"cores"`
	Uptime     float64     `json:"uptime"`
	BootTime   int64       `json:"boot_time"`
	Load       [3]float64  `json:"load"`
	CPU        float64     `json:"cpu"`
	Mem        Memory      `json:"mem"`
	Interfaces []Interface `json:"interfaces"`
}

// ---- hardware (ds218plus-hw) ----

// HWState mirrors /run/ds218plus/state.json.
type HWState struct {
	Time       int64              `json:"time"`
	CPUTemp    *float64           `json:"cpu_temp"`
	DiskTemps  map[string]float64 `json:"disk_temps"`
	FanPercent *int               `json:"fan_percent"`
	FanMode    string             `json:"fan_mode"`
	Bays       map[string]string  `json:"bays"`
	Disks      map[string]string  `json:"disks"`
	Status     string             `json:"status"`
}

type Hardware struct {
	Available bool    `json:"available"`
	None      bool    `json:"none,omitempty"` // a machine without a hardware service
	Model     string  `json:"model"`
	Stale     bool    `json:"stale"`
	Age       float64 `json:"age"`
	FanManual bool    `json:"fan_manual"`
	// BootFallback: the last Debian boot did not complete, this boot came up via the fallback
	// of the boot attempt counter (ds218plus-start-ok writes /run/ds218plus/startversuch).
	BootFallback bool     `json:"boot_fallback"`
	Error        string   `json:"error,omitempty"`
	State        *HWState `json:"state,omitempty"`
}

// ---- ups (NUT) ----

// UPSState is what the UPS reports. Status is OL (on line), OB (on battery)
// or LB (on battery, battery low); StatusRaw keeps NUT's ups.status.
type UPSState struct {
	Status    string   `json:"status"`
	StatusRaw string   `json:"status_raw,omitempty"`
	Charge    *float64 `json:"charge,omitempty"`  // percent
	Runtime   *int     `json:"runtime,omitempty"` // seconds
	Load      *float64 `json:"load,omitempty"`    // percent
	Voltage   *float64 `json:"voltage,omitempty"` // input, volts
	Model     string   `json:"model,omitempty"`
}

// UPS is the API answer of GET /api/ups and the content of the status file.
type UPS struct {
	Enabled             bool      `json:"enabled"`
	Available           bool      `json:"available"`
	Time                int64     `json:"time"`
	Error               string    `json:"error,omitempty"`
	State               *UPSState `json:"state,omitempty"`
	OnBattery           bool      `json:"on_battery"`
	LowBattery          bool      `json:"low_battery"`
	ShutdownRecommended bool      `json:"shutdown_recommended"`
	ShutdownOrder       []string  `json:"shutdown_order,omitempty"`
}

// ---- storage ----

type Btrfs struct {
	DeviceSize    uint64  `json:"device_size"`
	Allocated     uint64  `json:"allocated"`
	Unallocated   uint64  `json:"unallocated"`
	Used          uint64  `json:"used"`
	FreeEstimated uint64  `json:"free_estimated"`
	DataRatio     float64 `json:"data_ratio"`
	MetadataRatio float64 `json:"metadata_ratio"`
}

type Filesystem struct {
	Mount  string       `json:"mount"`
	Device string       `json:"device"`
	FSType string       `json:"fstype"`
	Size   uint64       `json:"size"`
	Used   uint64       `json:"used"`
	Avail  uint64       `json:"avail"`
	Btrfs  *Btrfs       `json:"btrfs,omitempty"`
	Scrub  *ScrubStatus `json:"scrub,omitempty"`
}

type SMART struct {
	Available       bool      `json:"available"`
	Passed          *bool     `json:"passed"`
	Standby         bool      `json:"standby"`
	PowerOnHours    int64     `json:"power_on_hours"`
	PowerCycles     int64     `json:"power_cycles"`
	Reallocated     int64     `json:"reallocated"`
	Pending         int64     `json:"pending"`
	Uncorrectable   int64     `json:"uncorrectable"`
	WearUsedPercent *int      `json:"wear_used_percent"`
	Temp            *float64  `json:"temp"`
	Model           string    `json:"model,omitempty"`
	Serial          string    `json:"serial,omitempty"`
	Firmware        string    `json:"firmware,omitempty"`
	Error           string    `json:"error,omitempty"`
	Checked         int64     `json:"checked"`
	SelfTest        *SelfTest `json:"self_test,omitempty"`
}

type Disk struct {
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Model      string   `json:"model"`
	Serial     string   `json:"serial"`
	Firmware   string   `json:"firmware"`
	Size       uint64   `json:"size"`
	Rotational bool     `json:"rotational"`
	Bay        int      `json:"bay"`
	Temp       *float64 `json:"temp"`
	SMART      *SMART   `json:"smart"`
}

type Storage struct {
	Filesystems []Filesystem `json:"filesystems"`
	Disks       []Disk       `json:"disks"`
	Errors      []string     `json:"errors,omitempty"`
}

// ---- services, containers, vms ----

type Service struct {
	Unit        string `json:"unit"`
	Description string `json:"description"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Enabled     string `json:"enabled"`
	MainPID     int    `json:"main_pid"`
	Memory      uint64 `json:"memory"`
	Since       int64  `json:"since"`
}

type Container struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	ImageID string   `json:"image_id,omitempty"`
	State   string   `json:"state"`
	Status  string   `json:"status"`
	Health  string   `json:"health,omitempty"`
	Created int64    `json:"created"`
	Project string   `json:"project,omitempty"`
	Service string   `json:"service,omitempty"`
	WorkDir string   `json:"workdir,omitempty"`
	Ports   []string `json:"ports"`
}

type Containers struct {
	Available  bool        `json:"available"`
	Error      string      `json:"error,omitempty"`
	Containers []Container `json:"containers"`
}

type VM struct {
	Name         string `json:"name"`
	UUID         string `json:"uuid"`
	State        string `json:"state"`
	VCPUs        int    `json:"vcpus"`
	MemoryKiB    uint64 `json:"memory_kib"`
	MaxMemoryKiB uint64 `json:"max_memory_kib"`
	Autostart    bool   `json:"autostart"`
	Persistent   bool   `json:"persistent"`
}

type VMs struct {
	Available  bool   `json:"available"`
	Error      string `json:"error,omitempty"`
	CockpitURL string `json:"cockpit_url,omitempty"`
	VMs        []VM   `json:"vms"`
}

// ---- updates ----

type Package struct {
	Name     string `json:"name"`
	From     string `json:"from"`
	To       string `json:"to"`
	Suite    string `json:"suite"`
	Security bool   `json:"security"`
}

type Unattended struct {
	LastRun int64    `json:"last_run"`
	Result  string   `json:"result"`
	Lines   []string `json:"lines"`
}

type Updates struct {
	Available      bool        `json:"available"`
	Error          string      `json:"error,omitempty"`
	Count          int         `json:"count"`
	Security       int         `json:"security"`
	Packages       []Package   `json:"packages"`
	CheckedAt      int64       `json:"checked_at"`
	Unattended     *Unattended `json:"unattended,omitempty"`
	RebootRequired bool        `json:"reboot_required"`
	RebootPackages []string    `json:"reboot_packages,omitempty"`
}

// ---- apps ----

type AppHealth struct {
	State     string `json:"state"` // up, down, unknown (not checked)
	Code      int    `json:"code,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Checked   int64  `json:"checked,omitempty"`
	Error     string `json:"error,omitempty"`
}

type App struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	DescriptionEN string    `json:"description_en,omitempty"`
	Icon          string    `json:"icon"`
	Category      string    `json:"category"`
	URL           string    `json:"url"`
	Embed         bool      `json:"embed,omitempty"`
	Health        AppHealth `json:"health"`
}

// Account is the result of a successful password check.
type Account struct {
	User   string   `json:"user"`
	Groups []string `json:"groups"`
	// UID of the account (0 = unknown). Needed to tell regular accounts (1000-59999) from system accounts.
	UID  int  `json:"uid,omitempty"`
	TOTP bool `json:"totp,omitempty"` // second factor active
	// Passkeys: the user has passkeys and [auth] passkeys is on
	Passkeys bool `json:"passkeys,omitempty"`
	// Herkunft: where the user may sign in from; nil = from everywhere
	Origin *LoginRule `json:"origin,omitempty"`
}

// ---- errors with a kind that survives the helper socket ----

type Kind string

const (
	KindInvalid     Kind = "invalid"     // bad input (400)
	KindDenied      Kind = "denied"      // wrong password, not allowed (401/403)
	KindNotFound    Kind = "notfound"    // unknown container, vm, ... (404)
	KindBusy        Kind = "busy"        // try again later (409)
	KindConflict    Kind = "conflict"    // collides with existing state, e.g. port or folder in use (409)
	KindUnavailable Kind = "unavailable" // component missing or down (503)
	KindInternal    Kind = "internal"    // everything else (500)
)

type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Errorf creates an error of the given kind.
func Errorf(k Kind, format string, a ...any) error {
	return &Error{Kind: k, Msg: fmt.Sprintf(format, a...)}
}

// KindOf returns the kind of err (KindInternal for foreign errors).
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindInternal
}

// ---- Samba shares (read only) ----

// Share is one section of smb.conf, global defaults already applied.
type Share struct {
	Name           string      `json:"name"`
	Path           string      `json:"path"`
	Comment        string      `json:"comment,omitempty"`
	Browseable     bool        `json:"browseable"`
	ReadOnly       bool        `json:"read_only"`
	GuestOK        bool        `json:"guest_ok"`
	Available      bool        `json:"available"`
	ValidUsers     []string    `json:"valid_users"`
	WriteList      []string    `json:"write_list,omitempty"`
	HideUnreadable bool        `json:"hide_unreadable"`
	Recycle        bool        `json:"recycle"`
	RecycleRepo    string      `json:"recycle_repo,omitempty"`
	ShadowCopy     bool        `json:"shadow_copy"`
	TimeMachine    bool        `json:"time_machine"`
	TimeMachineMax string      `json:"time_machine_max_size,omitempty"`
	NFS            *ShareNFS   `json:"nfs,omitempty"`     // export read from /etc/exports.d
	PerUser        bool        `json:"per_user"`          // path contains %U, %u, %S ...
	Special        string      `json:"special,omitempty"` // "homes"
	FS             *Filesystem `json:"fs,omitempty"`      // file system that holds the path
}

// ShareNFS is the NFS export of a share as found on disk.
type ShareNFS struct {
	Enabled   bool     `json:"enabled"`
	Clients   []string `json:"clients"`
	ReadOnly  bool     `json:"read_only"`
	AllSquash bool     `json:"all_squash,omitempty"`
	AnonUID   int      `json:"anon_uid,omitempty"`
	AnonGID   int      `json:"anon_gid,omitempty"`
}

type SambaGlobal struct {
	Workgroup     string `json:"workgroup,omitempty"`
	NetbiosName   string `json:"netbios_name,omitempty"`
	ServerString  string `json:"server_string,omitempty"`
	Security      string `json:"security,omitempty"`
	MinProtocol   string `json:"min_protocol,omitempty"`
	ServerSigning string `json:"server_signing,omitempty"`
	SMBEncrypt    string `json:"smb_encrypt,omitempty"`
}

// SMBConnection is one connected share (tree connect) with its session data.
type SMBConnection struct {
	Share     string `json:"share"`
	User      string `json:"user"`
	Group     string `json:"group,omitempty"`
	Machine   string `json:"machine"`
	Address   string `json:"address,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	Since     int64  `json:"since,omitempty"`
	Encrypted bool   `json:"encrypted"`
	Signed    bool   `json:"signed"`
}

type SambaStatus struct {
	Available   bool            `json:"available"`
	Error       string          `json:"error,omitempty"`
	Version     string          `json:"version,omitempty"`
	Sessions    int             `json:"sessions"`
	Connections []SMBConnection `json:"connections"`
}

type Shares struct {
	Available  bool        `json:"available"`
	Error      string      `json:"error,omitempty"`
	ConfigFile string      `json:"config_file"`
	Global     SambaGlobal `json:"global"`
	Shares     []Share     `json:"shares"`
	Status     SambaStatus `json:"status"`
	// NFSInstalled: nfs-kernel-server is present, exports can be activated.
	NFSInstalled bool `json:"nfs_installed"`
}

// ---- snapshots (btrbk) ----

type Snapshot struct {
	Name string `json:"name"`
	Time int64  `json:"time"`
	// Change is the short summary of what changed since the previous snapshot of
	// the share (only in GET /api/snapshots?changes=1, administrators).
	Change *SnapChange `json:"change,omitempty"`
}

// SnapChange is the short form of snapdiff.Summary. State: ready, pending,
// running, failed or oldest (no earlier snapshot to compare with).
type SnapChange struct {
	State        string   `json:"state"`
	Created      int      `json:"created,omitempty"`
	Modified     int      `json:"modified,omitempty"`
	Deleted      int      `json:"deleted,omitempty"`
	Renamed      int      `json:"renamed,omitempty"`
	MetadataOnly int      `json:"metadata_only,omitempty"`
	Added        int64    `json:"added,omitempty"`
	Removed      int64    `json:"removed,omitempty"`
	Flags        []string `json:"flags,omitempty"`
	Partial      bool     `json:"partial,omitempty"`
}

// SnapGroupChanges is the progress of the change summaries of one share.
type SnapGroupChanges struct {
	Total    int  `json:"total"`
	Computed int  `json:"computed"`
	Failed   int  `json:"failed"`
	Running  bool `json:"running"`
}

type SnapshotGroup struct {
	Name      string     `json:"name"`
	Count     int        `json:"count"`
	Oldest    int64      `json:"oldest"`
	Newest    int64      `json:"newest"`
	Stale     bool       `json:"stale"`
	Snapshots []Snapshot `json:"snapshots"` // newest first
	// Changes is the progress of the summaries (only with ?changes=1).
	Changes *SnapGroupChanges `json:"changes,omitempty"`
}

type TimerInfo struct {
	Unit   string `json:"unit"`
	Found  bool   `json:"found"`
	Active string `json:"active"`
	Last   int64  `json:"last,omitempty"`
	Next   int64  `json:"next,omitempty"`
}

type Snapshots struct {
	Available   bool            `json:"available"`
	Error       string          `json:"error,omitempty"`
	Dir         string          `json:"dir"`
	Retention   string          `json:"retention,omitempty"`
	MaxAgeHours int             `json:"max_age_hours"`
	Total       int             `json:"total"`
	Timer       *TimerInfo      `json:"timer,omitempty"`
	Groups      []SnapshotGroup `json:"groups"`
	Unknown     []string        `json:"unknown,omitempty"` // entries without a btrbk timestamp
}

// ---- network (read only) ----

type NetInterface struct {
	Name        string   `json:"name"`
	Index       int      `json:"index"`
	Kind        string   `json:"kind"` // ethernet, bridge, wireless, virtual, loopback
	State       string   `json:"state"`
	Carrier     bool     `json:"carrier"`
	MAC         string   `json:"mac,omitempty"`
	MTU         int      `json:"mtu"`
	SpeedMbps   int      `json:"speed_mbps"`
	Master      string   `json:"master,omitempty"` // bridge this port belongs to
	Ports       []string `json:"ports,omitempty"`  // ports of a bridge
	IPv4        []string `json:"ipv4"`
	IPv6        []string `json:"ipv6"`
	NetworkFile string   `json:"network_file,omitempty"` // systemd-networkd .network file
	RXBytes     uint64   `json:"rx_bytes"`
	TXBytes     uint64   `json:"tx_bytes"`
}

type Route struct {
	Gateway string `json:"gateway"`
	Dev     string `json:"dev"`
	Metric  int    `json:"metric"`
}

type DNSInfo struct {
	Servers  []string `json:"servers"`
	Search   []string `json:"search,omitempty"`
	Resolver string   `json:"resolver,omitempty"` // "systemd-resolved" when the stub is used
	Upstream []string `json:"upstream,omitempty"`
}

type Network struct {
	Hostname   string         `json:"hostname"`
	Interfaces []NetInterface `json:"interfaces"`
	Gateway4   *Route         `json:"gateway4,omitempty"`
	Gateway6   *Route         `json:"gateway6,omitempty"`
	DNS        DNSInfo        `json:"dns"`
}

// ---- journal ----

type LogLine struct {
	T        int64  `json:"t"`        // unix milliseconds
	Priority int    `json:"priority"` // syslog priority 0 (emerg) .. 7 (debug)
	Identity string `json:"identity,omitempty"`
	PID      string `json:"pid,omitempty"`
	Msg      string `json:"msg"`
}

// VMSnapshot is one libvirt snapshot of a domain (internal qcow2 snapshots
// are the only kind the portal creates; external ones are shown read-only).
type VMSnapshot struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Created     int64    `json:"created"` // Unix seconds
	State       string   `json:"state,omitempty"`
	Parent      string   `json:"parent,omitempty"`
	Auto        bool     `json:"auto"`     // made by the "before stop" switch (name auto-…)
	External    bool     `json:"external"` // external snapshot: no revert, not removed by the portal
	Revert      []string `json:"revert_commands,omitempty"`
}

// VMSnapshotSettings are the per-VM switches.
type VMSnapshotSettings struct {
	AutoBeforeStop bool `json:"auto_before_stop"` // snapshot before the portal shuts down or reboots the VM
	Keep           int  `json:"keep"`             // automatic snapshots kept (1…20)
}

// VMSnapshotInfo is the snapshot view of one domain.
type VMSnapshotInfo struct {
	VM           string             `json:"vm"`
	State        string             `json:"state"`
	Supported    bool               `json:"supported"`
	Reason       string             `json:"reason,omitempty"`        // code: not_qcow2, no_disk
	ReasonDetail string             `json:"reason_detail,omitempty"` // e.g. "vda: raw"
	Snapshots    []VMSnapshot       `json:"snapshots"`
	Settings     VMSnapshotSettings `json:"settings"`
	CanClone     bool               `json:"can_clone"`
	CloneReason  string             `json:"clone_reason,omitempty"` // code: running, no_tool
}
