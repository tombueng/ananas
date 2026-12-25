// Package docker is a minimal client for the Docker Engine API over the
// Unix socket. Only the calls the portal needs are implemented.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

type Client struct {
	socket string
	hc     *http.Client
}

func New(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    2,
		IdleConnTimeout: 30 * time.Second,
	}
	return &Client{socket: socket, hc: &http.Client{Transport: tr, Timeout: 40 * time.Second}}
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// ValidID accepts container IDs and names.
func ValidID(id string) bool { return idRe.MatchString(id) }

func (c *Client) do(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "Docker not reachable at %s: %v", c.socket, err)
	}
	return resp, nil
}

func apiError(resp *http.Response) error {
	var e struct {
		Message string `json:"message"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = json.Unmarshal(b, &e)
	if e.Message == "" {
		e.Message = strings.TrimSpace(string(b))
	}
	kind := model.KindInternal
	switch resp.StatusCode {
	case http.StatusNotFound:
		kind = model.KindNotFound
	case http.StatusConflict:
		kind = model.KindBusy
	case http.StatusBadRequest:
		kind = model.KindInvalid
	}
	return model.Errorf(kind, "docker: %s (HTTP %d)", e.Message, resp.StatusCode)
}

type apiContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

// List returns all containers, running or not.
func (c *Client) List(ctx context.Context) ([]model.Container, error) {
	resp, err := c.do(ctx, http.MethodGet, "/containers/json?all=1")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp)
	}
	var raw []apiContainer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	return convert(raw), nil
}

func convert(raw []apiContainer) []model.Container {
	out := make([]model.Container, 0, len(raw))
	for _, r := range raw {
		ct := model.Container{ID: shortID(r.ID), Image: r.Image, ImageID: r.ImageID, State: r.State, Status: r.Status,
			Created: r.Created, Project: r.Labels["com.docker.compose.project"],
			Service: r.Labels["com.docker.compose.service"], WorkDir: r.Labels["com.docker.compose.project.working_dir"],
			Ports: []string{}}
		if len(r.Names) > 0 {
			ct.Name = strings.TrimPrefix(r.Names[0], "/")
		}
		switch {
		case strings.Contains(r.Status, "(healthy)"):
			ct.Health = "healthy"
		case strings.Contains(r.Status, "(unhealthy)"):
			ct.Health = "unhealthy"
		case strings.Contains(r.Status, "(health: starting)"):
			ct.Health = "starting"
		}
		seen := map[string]bool{}
		for _, p := range r.Ports {
			if p.PublicPort == 0 {
				continue
			}
			s := fmt.Sprintf("%d→%d/%s", p.PublicPort, p.PrivatePort, p.Type)
			if !seen[s] { // IPv4 and IPv6 bindings appear twice
				seen[s] = true
				ct.Ports = append(ct.Ports, s)
			}
		}
		out = append(out, ct)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Actions allowed on containers.
var Actions = map[string]bool{"start": true, "stop": true, "restart": true}

// Action starts, stops or restarts a container.
func (c *Client) Action(ctx context.Context, id, action string) error {
	if !ValidID(id) {
		return model.Errorf(model.KindInvalid, "invalid container id")
	}
	if !Actions[action] {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	path := "/containers/" + url.PathEscape(id) + "/" + action
	if action != "start" {
		path += "?t=20"
	}
	resp, err := c.do(ctx, http.MethodPost, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusNotModified, http.StatusOK:
		return nil
	}
	return apiError(resp)
}

// Logs returns the last tail lines of stdout and stderr.
func (c *Client) Logs(ctx context.Context, id string, tail int) ([]string, error) {
	if !ValidID(id) {
		return nil, model.Errorf(model.KindInvalid, "invalid container id")
	}
	if tail < 1 || tail > 2000 {
		tail = 200
	}
	// A container with a TTY sends a raw stream, otherwise it is multiplexed.
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json")
	if err != nil {
		return nil, err
	}
	var info struct {
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, apiError(resp)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&info)
	resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("docker inspect: %w", err)
	}
	q := "stdout=1&stderr=1&timestamps=1&tail=" + strconv.Itoa(tail)
	resp, err = c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs?"+q)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if !info.Config.Tty {
		body = Demux(body)
	}
	return SplitLines(body, tail), nil
}

// Demux strips the 8-byte frame headers of a multiplexed log stream.
func Demux(b []byte) []byte {
	var out bytes.Buffer
	for len(b) >= 8 {
		size := int(binary.BigEndian.Uint32(b[4:8]))
		if b[0] > 2 || b[1] != 0 || b[2] != 0 || b[3] != 0 || size > len(b)-8 {
			out.Write(b) // not a frame: treat the rest as raw text
			return out.Bytes()
		}
		out.Write(b[8 : 8+size])
		b = b[8+size:]
	}
	out.Write(b)
	return out.Bytes()
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// SplitLines removes ANSI colour codes, limits line length and keeps the
// last max lines.
func SplitLines(b []byte, max int) []string {
	b = ansiRe.ReplaceAll(b, nil)
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), "\r")
		if len(l) > 4000 {
			l = l[:4000] + " …"
		}
		lines = append(lines, l)
	}
	if len(lines) > max {
		lines = lines[len(lines)-max:]
	}
	if lines == nil {
		lines = []string{}
	}
	return lines
}

// Events returns the raw JSON event stream between since and until (unix
// seconds) for container die/oom/restart events. With until set, the
// daemon ends the stream itself.
func (c *Client) Events(ctx context.Context, since, until int64) ([]byte, error) {
	filters := url.QueryEscape(`{"type":["container"],"event":["die","oom","restart"]}`)
	resp, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/events?since=%d&until=%d&filters=%s", since, until, filters))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// RemoveImage deletes an image by reference without force: Docker refuses
// (KindBusy) while any container – running or stopped – still uses it.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	if !imageRefRe.MatchString(ref) {
		return model.Errorf(model.KindInvalid, "invalid image reference %q", ref)
	}
	resp, err := c.do(ctx, http.MethodDelete, "/images/"+ref)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return apiError(resp)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return nil
}

var imageRefRe = regexp.MustCompile(`^[a-z0-9][a-z0-9./_-]*(:[A-Za-z0-9._-]+)?(@sha256:[a-f0-9]{64})?$`)

// ImageDetails are the fields of GET /images/{id}/json the update check needs.
type ImageDetails struct {
	RepoDigests  []string `json:"RepoDigests"`
	RepoTags     []string `json:"RepoTags"`
	Os           string   `json:"Os"`
	Architecture string   `json:"Architecture"`
	Variant      string   `json:"Variant"`
}

var imageIDRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// InspectImage reads RepoDigests and platform of an image (by ID).
func (c *Client) InspectImage(ctx context.Context, id string) (ImageDetails, error) {
	var d ImageDetails
	if !imageIDRe.MatchString(id) {
		return d, model.Errorf(model.KindInvalid, "invalid image id")
	}
	resp, err := c.do(ctx, http.MethodGet, "/images/"+id+"/json")
	if err != nil {
		return d, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return d, apiError(resp)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&d)
	return d, err
}

// Images lists the images of all running containers with their digests.
func (c *Client) Images(ctx context.Context) ([]model.ImageInfo, error) {
	cts, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	cache := map[string]ImageDetails{}
	out := []model.ImageInfo{}
	for _, ct := range cts {
		if ct.State != "running" {
			continue
		}
		info := model.ImageInfo{Container: ct.Name, Project: ct.Project, Service: ct.Service, State: ct.State,
			Image: ct.Image, ImageID: ct.ImageID, RepoDigests: []string{}}
		d, ok := cache[ct.ImageID]
		if !ok && ct.ImageID != "" {
			if d, err = c.InspectImage(ctx, ct.ImageID); err == nil {
				cache[ct.ImageID] = d
				ok = true
			}
		}
		if ok {
			if d.RepoDigests != nil {
				info.RepoDigests = d.RepoDigests
			}
			info.OS, info.Arch, info.Variant = d.Os, d.Architecture, d.Variant
		}
		out = append(out, info)
	}
	return out, nil
}

// BridgeContainers lists containers in macvlan/ipvlan networks whose parent
// is the given interface (or a VLAN on it) – they lose connectivity
// briefly when the interface is reconfigured.
func (c *Client) BridgeContainers(ctx context.Context, iface string) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/networks")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp)
	}
	var nets []struct {
		ID      string            `json:"Id"`
		Name    string            `json:"Name"`
		Driver  string            `json:"Driver"`
		Options map[string]string `json:"Options"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&nets); err != nil {
		return nil, err
	}
	var out []string
	for _, n := range nets {
		parent := n.Options["parent"]
		if (n.Driver != "macvlan" && n.Driver != "ipvlan") || (parent != iface && !strings.HasPrefix(parent, iface+".")) {
			continue
		}
		r, err := c.do(ctx, http.MethodGet, "/networks/"+n.ID)
		if err != nil {
			continue
		}
		var full struct {
			Containers map[string]struct {
				Name string `json:"Name"`
			} `json:"Containers"`
		}
		if r.StatusCode == http.StatusOK {
			json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&full)
		}
		r.Body.Close()
		for _, ct := range full.Containers {
			out = append(out, ct.Name+"\x00"+n.Driver+" "+n.Name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Stats are the numbers of one sample of a container.
type Stats struct {
	// CPUPercent is relative to one core (200 = two cores busy).
	CPUPercent float64 `json:"cpu_percent"`
	MemBytes   int64   `json:"mem_bytes"`
	MemLimit   int64   `json:"mem_limit"`
	NetRx      int64   `json:"net_rx"`
	NetTx      int64   `json:"net_tx"`
	PIDs       int     `json:"pids"`
}

// Stats takes one sample (GET /containers/{id}/stats?stream=false). The memory
// is what the container uses without file cache.
func (c *Client) Stats(ctx context.Context, id string) (Stats, error) {
	var st Stats
	if !ValidID(id) {
		return st, model.Errorf(model.KindInvalid, "invalid container id")
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/stats?stream=false")
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, apiError(resp)
	}
	var raw struct {
		CPU struct {
			Usage struct {
				Total uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			System uint64 `json:"system_cpu_usage"`
			Online int    `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPU struct {
			Usage struct {
				Total uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			System uint64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		Mem struct {
			Usage uint64            `json:"usage"`
			Limit uint64            `json:"limit"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
		Nets map[string]struct {
			Rx uint64 `json:"rx_bytes"`
			Tx uint64 `json:"tx_bytes"`
		} `json:"networks"`
		PIDs struct {
			Current int `json:"current"`
		} `json:"pids_stats"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return st, fmt.Errorf("docker stats: %w", err)
	}
	dCPU := float64(raw.CPU.Usage.Total) - float64(raw.PreCPU.Usage.Total)
	dSys := float64(raw.CPU.System) - float64(raw.PreCPU.System)
	if dCPU > 0 && dSys > 0 {
		n := raw.CPU.Online
		if n < 1 {
			n = 1
		}
		st.CPUPercent = dCPU / dSys * float64(n) * 100
	}
	mem := raw.Mem.Usage
	if f := raw.Mem.Stats["inactive_file"]; f > 0 && f < mem {
		mem -= f
	} else if f := raw.Mem.Stats["cache"]; f > 0 && f < mem {
		mem -= f
	}
	st.MemBytes, st.MemLimit = int64(mem), int64(raw.Mem.Limit)
	for _, n := range raw.Nets {
		st.NetRx += int64(n.Rx)
		st.NetTx += int64(n.Tx)
	}
	st.PIDs = raw.PIDs.Current
	return st, nil
}
