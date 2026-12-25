package imageupdate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// Statuses.
const (
	Current = "current"
	Update  = "update"
	Unknown = "unknown"
	Local   = "local"   // built locally / retagged: no registry to ask
	Pinned  = "pinned"  // reference with @sha256:… – never changes
	Pending = "pending" // not checked yet
)

const (
	maxDetections = 300
	keepDetection = 35 * 24 * time.Hour
	errRetry      = time.Hour // unknown results are retried sooner than TTL
)

type refState struct {
	Remote    string            `json:"remote,omitempty"`
	MediaType string            `json:"media_type,omitempty"`
	Platform  map[string]string `json:"platform,omitempty"` // "linux/amd64" -> manifest digest
	Checked   int64             `json:"checked"`
	Err       string            `json:"err,omitempty"`
	// first detection of an update per local image ("<digests>" or "id:<image id>")
	Updates map[string]int64 `json:"updates,omitempty"`
	// older state files: one key per reference (migrated on load)
	UpdateSince int64  `json:"update_since,omitempty"`
	UpdateKey   string `json:"update_key,omitempty"`
	NotFound    bool   `json:"not_found,omitempty"` // registry does not know repo/tag
	// for images without RepoDigests: digests per platform that may equal the image ID
	ByID map[string]Manifests `json:"by_id,omitempty"`
}

type persisted struct {
	Version    int                    `json:"version"`
	LastCheck  int64                  `json:"last_check"`
	Refs       map[string]*refState   `json:"refs"`
	Detections []model.ImageDetection `json:"detections"`
}

// Checker keeps the results (6 h by default) and the history of newly
// detected updates. It runs in the unprivileged web process; the image
// list comes from the root helper.
type Checker struct {
	Images    func(ctx context.Context) ([]model.ImageInfo, error)
	Client    *Client
	StateFile string // "" = memory only
	TTL       time.Duration
	Now       func() time.Time
	Logf      func(string, ...any)

	mu       sync.Mutex
	loaded   bool
	st       persisted
	checking bool
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Checker) ttl() time.Duration {
	if c.TTL > 0 {
		return c.TTL
	}
	return 6 * time.Hour
}

func (c *Checker) loadLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	c.st = persisted{Version: 1, Refs: map[string]*refState{}}
	if c.StateFile == "" {
		return
	}
	if b, err := os.ReadFile(c.StateFile); err == nil {
		var p persisted
		if json.Unmarshal(b, &p) == nil && p.Refs != nil {
			for _, rs := range p.Refs {
				if rs.UpdateKey != "" && rs.Updates == nil {
					rs.Updates = map[string]int64{rs.UpdateKey: rs.UpdateSince}
				}
				rs.UpdateKey, rs.UpdateSince = "", 0
			}
			c.st = p
		}
	}
}

func (c *Checker) saveLocked() {
	if c.StateFile == "" {
		return
	}
	b, _ := json.MarshalIndent(c.st, "", " ")
	if err := os.MkdirAll(filepath.Dir(c.StateFile), 0o750); err == nil {
		if err := fsx.WriteFileAtomic(c.StateFile, b, 0o640); err != nil && c.Logf != nil {
			c.Logf("image updates: %v", err)
		}
	}
}

// classification without network
type item struct {
	info   model.ImageInfo
	ref    Ref
	status string // Local, Pinned or "" (needs the registry)
	reason string
	local  []string // digests of the same repository
	byID   bool     // no RepoDigest of this repository (docker load, retagged): compare the image ID
}

func classify(info model.ImageInfo) item {
	it := item{info: info}
	r, err := ParseRef(info.Image)
	if err != nil {
		it.status, it.reason = Local, "started from an image ID"
		return it
	}
	it.ref = r
	if r.Digest != "" {
		it.status, it.reason = Pinned, "pinned by digest"
		return it
	}
	for _, rd := range info.RepoDigests {
		if d, ok := SameRepo(r, rd); ok {
			it.local = append(it.local, d)
		}
	}
	// no digest of this repository (image loaded with `docker load`, built
	// locally or retagged): the registry decides – by comparing the image ID
	// with the config digest of its manifest
	it.byID = len(it.local) == 0
	if it.byID && !strings.HasPrefix(info.ImageID, "sha256:") {
		it.status, it.reason = Local, "no image ID to compare"
	}
	return it
}

// updateKey identifies the local image an update refers to.
func updateKey(it item) string {
	if it.byID {
		return "id:" + it.info.ImageID
	}
	return strings.Join(it.local, ",")
}

func platformKey(i model.ImageInfo) string {
	k := i.OS + "/" + i.Arch
	if i.Variant != "" {
		k += "/" + i.Variant
	}
	return k
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// statusOf evaluates one item against the cached registry answer.
func statusOf(it item, rs *refState) (string, string) {
	if it.status != "" {
		return it.status, it.reason
	}
	if rs == nil || rs.Checked == 0 {
		return Pending, ""
	}
	if it.byID {
		if rs.NotFound {
			return Local, "not found in a registry (built locally or private)"
		}
		if rs.Err != "" {
			return Unknown, rs.Err
		}
		m, ok := rs.ByID[platformKey(it.info)]
		if !ok || m.Config == "" {
			return Pending, ""
		}
		id := it.info.ImageID
		if id == m.Config || id == m.Manifest || (m.Index != "" && id == m.Index) {
			return Current, ""
		}
		return Update, ""
	}
	if rs.Err != "" {
		return Unknown, rs.Err
	}
	if contains(it.local, rs.Remote) {
		return Current, ""
	}
	if d := rs.Platform[platformKey(it.info)]; d != "" && contains(it.local, d) {
		return Current, ""
	}
	return Update, ""
}

// Check asks the registries for every image whose result is older than
// the TTL (force: all). Unreachable registries give "unknown".
func (c *Checker) Check(ctx context.Context, force bool) error {
	c.mu.Lock()
	if c.checking {
		c.mu.Unlock()
		return nil
	}
	c.checking = true
	c.loadLocked()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.checking = false
		c.mu.Unlock()
	}()

	infos, err := c.Images(ctx)
	if err != nil {
		return err
	}
	now := c.now()
	// one registry request per reference, even if several containers use it
	byRef := map[string][]item{}
	for _, info := range infos {
		it := classify(info)
		if it.status == "" {
			byRef[info.Image] = append(byRef[info.Image], it)
		}
	}
	refs := make([]string, 0, len(byRef))
	for r := range byRef {
		refs = append(refs, r)
	}
	sort.Strings(refs)
	for _, name := range refs {
		items := byRef[name]
		c.mu.Lock()
		rs := c.st.Refs[name]
		c.mu.Unlock()
		if !force && rs != nil {
			age := now.Sub(time.Unix(rs.Checked, 0))
			if age < c.ttl() && (rs.Err == "" || age < errRetry) {
				continue
			}
		}
		n := &refState{Checked: now.Unix(), Platform: map[string]string{}}
		if rs != nil {
			n.Updates = rs.Updates
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		needHead := false
		for _, it := range items {
			needHead = needHead || !it.byID
		}
		var remote Remote
		err := error(nil)
		if needHead {
			remote, err = c.Client.Head(cctx, items[0].ref)
		}
		// images without RepoDigests: config digest of the platform manifest
		for _, it := range items {
			if err != nil || !it.byID {
				continue
			}
			k := platformKey(it.info)
			if _, done := n.ByID[k]; done {
				continue
			}
			m, merr := c.Client.ConfigDigest(cctx, it.ref, it.info.OS, it.info.Arch, it.info.Variant)
			if merr != nil {
				if !needHead {
					err = merr // the registry answer for the whole reference
				}
				continue
			}
			if n.ByID == nil {
				n.ByID = map[string]Manifests{}
			}
			n.ByID[k] = m
			if !needHead {
				remote.Digest = m.Index
				if remote.Digest == "" {
					remote.Digest = m.Manifest
				}
			}
		}
		if err != nil {
			n.Err = shortErr(err)
			n.NotFound = errors.Is(err, ErrNotInRegistry)
		} else {
			n.Remote, n.MediaType = remote.Digest, remote.MediaType
			if needHead && IsIndex(remote.MediaType) {
				// RepoDigests may hold the platform manifest instead of the index
				for _, it := range items {
					if contains(it.local, remote.Digest) || it.info.Arch == "" {
						continue
					}
					k := platformKey(it.info)
					if _, done := n.Platform[k]; done {
						continue
					}
					if d, err := c.Client.PlatformDigest(cctx, it.ref, it.info.OS, it.info.Arch, it.info.Variant); err == nil {
						n.Platform[k] = d
					}
				}
			}
		}
		cancel()
		c.mu.Lock()
		c.st.Refs[name] = n
		c.mu.Unlock()
	}

	// note newly detected updates
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, info := range infos {
		it := classify(info)
		rs := c.st.Refs[info.Image]
		status, _ := statusOf(it, rs)
		if rs == nil {
			continue
		}
		key := updateKey(it)
		switch status {
		case Update:
			if rs.Updates[key] == 0 {
				if rs.Updates == nil {
					rs.Updates = map[string]int64{}
				}
				rs.Updates[key] = now.Unix()
				c.st.Detections = append(c.st.Detections, model.ImageDetection{Time: now.Unix(), Image: info.Image,
					Container: info.Container, Project: info.Project, Digest: rs.Remote})
			}
		case Current:
			delete(rs.Updates, key)
		}
	}
	var keep []model.ImageDetection
	for _, d := range c.st.Detections {
		if now.Sub(time.Unix(d.Time, 0)) < keepDetection {
			keep = append(keep, d)
		}
	}
	if len(keep) > maxDetections {
		keep = keep[len(keep)-maxDetections:]
	}
	c.st.Detections = keep
	c.st.LastCheck = now.Unix()
	c.saveLocked()
	return nil
}

func shortErr(err error) string {
	s := err.Error()
	if !errors.Is(err, ErrUnknown) {
		s = "unknown: " + s
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// Status combines the current container list with the cached results.
func (c *Checker) Status(ctx context.Context) model.ImageUpdates {
	out := model.ImageUpdates{CacheHours: int(c.ttl().Hours()), Counts: map[string]int{},
		Containers: []model.ImageUpdate{}, Stacks: []model.ImageStack{}}
	infos, err := c.Images(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Available = true
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	out.Checking, out.LastCheck = c.checking, c.st.LastCheck
	if c.st.LastCheck > 0 {
		out.NextCheck = c.st.LastCheck + int64(c.ttl().Seconds())
	}
	stacks := map[string]*model.ImageStack{}
	for _, info := range infos {
		it := classify(info)
		rs := c.st.Refs[info.Image]
		status, reason := statusOf(it, rs)
		u := model.ImageUpdate{Container: info.Container, Project: info.Project, Service: info.Service,
			Image: info.Image, Status: status, Reason: reason}
		if len(it.local) > 0 {
			u.LocalDigest, u.Method = it.local[0], "digest"
		} else if it.byID && it.status == "" {
			u.LocalDigest, u.Method = info.ImageID, "image_id"
		}
		if rs != nil && it.status == "" {
			u.Checked, u.RemoteDigest = rs.Checked, rs.Remote
			if status == Update {
				u.UpdateSince = rs.Updates[updateKey(it)]
			}
		}
		out.Counts[status]++
		out.Containers = append(out.Containers, u)
		if info.Project != "" {
			s := stacks[info.Project]
			if s == nil {
				s = &model.ImageStack{Name: info.Project}
				stacks[info.Project] = s
			}
			s.Containers++
			switch status {
			case Update:
				s.Updates++
			case Unknown:
				s.Unknown++
			}
		}
	}
	sort.Slice(out.Containers, func(i, j int) bool {
		a, b := out.Containers[i], out.Containers[j]
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		return a.Container < b.Container
	})
	for _, s := range stacks {
		out.Stacks = append(out.Stacks, *s)
	}
	sort.Slice(out.Stacks, func(i, j int) bool { return out.Stacks[i].Name < out.Stacks[j].Name })
	return out
}

// Detections returns the newly detected updates (for the timeline).
func (c *Checker) Detections() []model.ImageDetection {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	return append([]model.ImageDetection(nil), c.st.Detections...)
}

// Start begins a forced check in the background unless one is running.
func (c *Checker) Start() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := c.Check(ctx, true); err != nil && c.Logf != nil {
			c.Logf("image updates: %v", err)
		}
	}()
}

// Run checks 2 minutes after start and then every hour (only results
// older than the TTL are refreshed).
func (c *Checker) Run(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			if err := c.Check(cctx, false); err != nil && c.Logf != nil {
				c.Logf("image updates: %v", err)
			}
			cancel()
			t.Reset(time.Hour)
		}
	}
}
