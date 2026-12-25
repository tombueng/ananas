// Package haos creates a Home Assistant OS virtual machine: it downloads the official disk image,
// unpacks it, defines a libvirt domain (UEFI, virtio, bridged network) and starts it.
package haos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/vms"
)

const (
	// API and download base are fixed; redirects are only followed to GitHub's own hosts.
	ReleaseAPI  = "https://api.github.com/repos/home-assistant/operating-system/releases/latest"
	DownloadFmt = "https://github.com/home-assistant/operating-system/releases/download/%s/haos_ova-%s.qcow2.xz"

	MinMemoryMB = 1024
	MaxMemoryMB = 32768
	MaxCPUs     = 16
	// NeedBytes is the room for the download, the unpacked image and some growth.
	NeedBytes = 8 << 30
)

var versionRe = regexp.MustCompile(`^\d{1,3}\.\d{1,3}(\.\d{1,3})?$`)
var bridgeRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,15}$`)
var dockerBridge = regexp.MustCompile(`^(docker\d*|br-[0-9a-f]{12}|virbr\d+)$`)

// ValidVersion reports whether s looks like a release number such as 14.2 or 15.2.1.
func ValidVersion(s string) bool { return versionRe.MatchString(s) }

// Client fetches release data and the image; tests replace the transport.
type Client struct {
	HTTP *http.Client
	API  string // empty: ReleaseAPI
}

func (c Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return fmt.Errorf("too many redirects")
		}
		h := req.URL.Hostname()
		if req.URL.Scheme != "https" || !(h == "github.com" || strings.HasSuffix(h, ".github.com") || strings.HasSuffix(h, ".githubusercontent.com")) {
			return fmt.Errorf("redirect to %s refused", h)
		}
		return nil
	}}
}

// Release is what is needed from the GitHub release.
type Release struct {
	Version string
	URL     string
	SHA256  string // from the asset digest; empty when GitHub does not give one
}

// Latest asks GitHub for the newest release and its image asset.
func (c Client) Latest(ctx context.Context) (Release, error) {
	api := c.API
	if api == "" {
		api = ReleaseAPI
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.client().Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Release{}, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return Release{}, err
	}
	if !ValidVersion(rel.Tag) {
		return Release{}, fmt.Errorf("unexpected release name %q", rel.Tag)
	}
	want := "haos_ova-" + rel.Tag + ".qcow2.xz"
	for _, a := range rel.Assets {
		if a.Name == want {
			r := Release{Version: rel.Tag, URL: a.URL}
			if sum, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && len(sum) == 64 {
				r.SHA256 = strings.ToLower(sum)
			}
			return r, nil
		}
	}
	return Release{}, fmt.Errorf("release %s has no image for virtual machines", rel.Tag)
}

// ReleaseFor builds the release for a pinned version (no checksum is known then).
func ReleaseFor(version string) (Release, error) {
	if !ValidVersion(version) {
		return Release{}, model.Errorf(model.KindInvalid, "invalid version %q", version)
	}
	return Release{Version: version, URL: fmt.Sprintf(DownloadFmt, version, version)}, nil
}

// Bridges lists network bridges that carry a LAN (Docker and libvirt NAT bridges are left out).
func Bridges(sysNet string) []string {
	ents, _ := os.ReadDir(sysNet)
	var out []string
	for _, e := range ents {
		n := e.Name()
		if dockerBridge.MatchString(n) {
			continue
		}
		if _, err := os.Stat(filepath.Join(sysNet, n, "bridge")); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ValidParams checks a request; defaults are not filled in here.
func ValidParams(p model.HAOSParams, bridges []string) error {
	if !vms.ValidName(p.Name) {
		return model.Errorf(model.KindInvalid, "invalid VM name (letters, digits, . _ + -, at most 64 characters)")
	}
	if p.MemoryMB < MinMemoryMB || p.MemoryMB > MaxMemoryMB {
		return model.Errorf(model.KindInvalid, "memory must be between %d and %d MB", MinMemoryMB, MaxMemoryMB)
	}
	if p.CPUs < 1 || p.CPUs > MaxCPUs {
		return model.Errorf(model.KindInvalid, "CPUs must be between 1 and %d", MaxCPUs)
	}
	if !bridgeRe.MatchString(p.Bridge) {
		return model.Errorf(model.KindInvalid, "invalid bridge name")
	}
	found := false
	for _, b := range bridges {
		found = found || b == p.Bridge
	}
	if !found {
		return model.Errorf(model.KindInvalid, "bridge %q does not exist", p.Bridge)
	}
	if p.Version != "" && !ValidVersion(p.Version) {
		return model.Errorf(model.KindInvalid, "invalid version %q", p.Version)
	}
	return nil
}

// DomainXML is the libvirt definition: UEFI without secure boot, virtio disk and network on the
// bridge, VNC on the loopback address only (the portal's console connects there), guest agent channel.
func DomainXML(p model.HAOSParams, image string) string {
	e := html.EscapeString
	return fmt.Sprintf(`<domain type='kvm'>
  <name>%s</name>
  <title>Home Assistant</title>
  <description>Home Assistant OS %s</description>
  <memory unit='MiB'>%d</memory>
  <vcpu placement='static'>%d</vcpu>
  <os firmware='efi'>
    <type arch='x86_64' machine='q35'>hvm</type>
    <firmware><feature enabled='no' name='secure-boot'/></firmware>
    <boot dev='hd'/>
  </os>
  <features><acpi/><apic/></features>
  <cpu mode='host-passthrough' check='none'/>
  <clock offset='utc'/>
  <on_poweroff>destroy</on_poweroff>
  <on_reboot>restart</on_reboot>
  <on_crash>restart</on_crash>
  <devices>
    <emulator>/usr/bin/qemu-system-x86_64</emulator>
    <disk type='file' device='disk'>
      <driver name='qemu' type='qcow2' discard='unmap'/>
      <source file='%s'/>
      <target dev='vda' bus='virtio'/>
    </disk>
    <interface type='bridge'>
      <source bridge='%s'/>
      <model type='virtio'/>
    </interface>
    <channel type='unix'>
      <target type='virtio' name='org.qemu.guest_agent.0'/>
    </channel>
    <serial type='pty'><target port='0'/></serial>
    <console type='pty'><target type='serial' port='0'/></console>
    <graphics type='vnc' port='-1' autoport='yes' listen='127.0.0.1'><listen type='address' address='127.0.0.1'/></graphics>
    <video><model type='virtio'/></video>
    <rng model='virtio'><backend model='random'>/dev/urandom</backend></rng>
  </devices>
</domain>
`, e(p.Name), e(p.Version), p.MemoryMB, p.CPUs, e(image), e(p.Bridge))
}

// Download fetches url to dest and returns the SHA-256 of what was written; progress goes to emit.
func (c Client) Download(ctx context.Context, rawURL, dest string, emit func(string)) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() != "github.com" {
		return "", fmt.Errorf("refusing to download from %q", rawURL)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	resp, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download answered %s", resp.Status)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var done int64
	last := time.Now()
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return "", werr
			}
			h.Write(buf[:n])
			done += int64(n)
			if time.Since(last) > 3*time.Second {
				last = time.Now()
				if resp.ContentLength > 0 {
					emit(fmt.Sprintf("downloaded %d of %d MB", done>>20, resp.ContentLength>>20))
				} else {
					emit(fmt.Sprintf("downloaded %d MB", done>>20))
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return "", rerr
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	emit(fmt.Sprintf("downloaded %d MB", done>>20))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Unpack runs xz -d on src and writes the result to dest.
func Unpack(ctx context.Context, src, dest string) error {
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "xz", "-dc", "--", src)
	cmd.Stdout = out
	var errb strings.Builder
	cmd.Stderr = &errb
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	err = cmd.Run()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("unpacking failed: %s", strings.TrimSpace(errb.String()+" "+err.Error()))
	}
	return nil
}
