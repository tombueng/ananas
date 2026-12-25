package priv

// PC backup (package clientbackup): a Kopia repository server on this
// machine for PCs and Macs. The helper only calls kopia and systemctl with
// fixed verbs; device names are validated again (clientbackup.ValidDevice).
// Everything is off unless [client_backup] enabled = true. Every change is
// audited (the generated password is only in the answer, never in the log).

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/chronik"
	"nasportal/internal/clientbackup"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

// ClientBackupArgs: Name = device, OS = windows|macos|linux, Action = start|stop.
type ClientBackupArgs struct {
	Name            string                 `json:"name,omitempty"`
	OS              string                 `json:"os,omitempty"`
	Action          string                 `json:"action,omitempty"`
	Confirm         string                 `json:"confirm,omitempty"`
	DeleteSnapshots bool                   `json:"delete_snapshots,omitempty"`
	Refresh         bool                   `json:"refresh,omitempty"`
	Retention       *model.ClientRetention `json:"retention,omitempty"`
}

// ClientBackupBackend is the privileged PC backup API.
type ClientBackupBackend interface {
	ClientBackupOverview(ctx context.Context, refresh bool) (model.ClientBackupOverview, error)
	ClientBackupInit(ctx context.Context) error
	ClientBackupServer(ctx context.Context, action string) error
	ClientBackupCreate(ctx context.Context, name, osName string) (model.ClientBackupCreated, error)
	ClientBackupPassword(ctx context.Context, name string) (model.ClientBackupCreated, error)
	ClientBackupLock(ctx context.Context, name string) error
	ClientBackupDelete(ctx context.Context, name string, deleteSnapshots bool, confirm string) error
	ClientBackupRetention(ctx context.Context, r model.ClientRetention) error
	ClientBackupSetup(ctx context.Context, name, osName string) (model.ClientBackupSetup, error)
}

var (
	_ ClientBackupBackend = (*Direct)(nil)
	_ ClientBackupBackend = Client{}
)

// clientBackupState lives inside Direct.
type clientBackupState struct {
	once sync.Once
	m    *clientbackup.Manager
	// tests: fake kopia and systemctl
	run clientbackup.Runner
}

// ClientBackupMgr builds the manager (also used by the helper loop).
func ClientBackupMgr(cfg config.Config, run clientbackup.Runner) *clientbackup.Manager {
	if run == nil {
		run = clientbackup.ExecRunner
	}
	return &clientbackup.Manager{Cfg: cfg.ClientBackup, Run: run, Notify: func(kind string, data map[string]any) {
		clientBackupEvent(cfg, kind, data)
	}}
}

func clientBackupEvent(cfg config.Config, kind string, data map[string]any) {
	body, _ := json.Marshal(map[string]any{"kind": kind, "t": time.Now().Unix(), "data": data})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// best effort: no history service is no reason to fail a check
	_, _ = (chronik.Client{Socket: cfg.Chronik.Socket}).Do(ctx, http.MethodPost, "events", nil, body)
	if cfg.Admin.AuditLog != "" {
		_ = (&audit.Log{Path: cfg.Admin.AuditLog}).Write(model.Actor{User: "portal (automatic)"}, kind, data, nil, "")
	}
}

func (d *Direct) clientBackup() *clientbackup.Manager {
	st := &d.cbackup
	st.once.Do(func() { st.m = ClientBackupMgr(d.cfg, st.run) })
	return st.m
}

func (d *Direct) ClientBackupOverview(ctx context.Context, refresh bool) (model.ClientBackupOverview, error) {
	return d.clientBackup().Overview(ctx, refresh), nil
}
func (d *Direct) ClientBackupInit(ctx context.Context) error { return d.clientBackup().Init(ctx) }
func (d *Direct) ClientBackupServer(ctx context.Context, action string) error {
	switch action {
	case "start":
		return d.clientBackup().ServerStart(ctx)
	case "stop":
		return d.clientBackup().ServerStop(ctx)
	}
	return model.Errorf(model.KindInvalid, "unknown action %q (start or stop)", action)
}
func (d *Direct) ClientBackupCreate(ctx context.Context, name, osName string) (model.ClientBackupCreated, error) {
	return d.clientBackup().CreateDevice(ctx, name, osName)
}
func (d *Direct) ClientBackupPassword(ctx context.Context, name string) (model.ClientBackupCreated, error) {
	return d.clientBackup().ResetPassword(ctx, name)
}
func (d *Direct) ClientBackupLock(ctx context.Context, name string) error {
	return d.clientBackup().Lock(ctx, name)
}
func (d *Direct) ClientBackupDelete(ctx context.Context, name string, deleteSnapshots bool, confirm string) error {
	return d.clientBackup().DeleteDevice(ctx, name, deleteSnapshots, confirm)
}
func (d *Direct) ClientBackupRetention(ctx context.Context, r model.ClientRetention) error {
	return d.clientBackup().SetRetention(ctx, r)
}
func (d *Direct) ClientBackupSetup(ctx context.Context, name, osName string) (model.ClientBackupSetup, error) {
	return d.clientBackup().Setup(ctx, name, osName)
}

// ClientBackupLoop runs in the helper: refreshes the status file for Pulse
// and writes events for devices without a recent snapshot. Does nothing
// while [client_backup] is off.
func (d *Direct) ClientBackupLoop(ctx context.Context, lg *log.Logger) {
	if !d.cfg.ClientBackup.Enabled {
		return
	}
	m := d.clientBackup() // the same manager as the operations: one lock for the state file
	t := time.NewTicker(time.Duration(d.cfg.ClientBackup.Interval) * time.Second)
	defer t.Stop()
	for {
		if err := m.Check(ctx); err != nil {
			lg.Printf("client backup: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func init() {
	need := func(b Backend) (ClientBackupBackend, error) {
		cb, ok := b.(ClientBackupBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage the PC backup")
		}
		return cb, nil
	}
	reg := func(op string, mutating bool, f func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error)) {
		adminOps[op] = opDef{mutating, func(ctx context.Context, b Backend, a Args) (any, error) {
			cb, err := need(b)
			if err != nil {
				return nil, err
			}
			var v ClientBackupArgs
			if a.ClientBackup != nil {
				v = *a.ClientBackup
			}
			return f(ctx, cb, v)
		}}
	}
	reg("client_backup.status", false, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return cb.ClientBackupOverview(ctx, v.Refresh)
	})
	reg("client_backup.setup", false, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return cb.ClientBackupSetup(ctx, v.Name, v.OS)
	})
	reg("client_backup.init", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return none(cb.ClientBackupInit(ctx))
	})
	reg("client_backup.server", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return none(cb.ClientBackupServer(ctx, v.Action))
	})
	reg("client_backup.create", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return cb.ClientBackupCreate(ctx, v.Name, v.OS)
	})
	reg("client_backup.password", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return cb.ClientBackupPassword(ctx, v.Name)
	})
	reg("client_backup.lock", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return none(cb.ClientBackupLock(ctx, v.Name))
	})
	reg("client_backup.delete", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		return none(cb.ClientBackupDelete(ctx, v.Name, v.DeleteSnapshots, v.Confirm))
	})
	reg("client_backup.retention", true, func(ctx context.Context, cb ClientBackupBackend, v ClientBackupArgs) (any, error) {
		if v.Retention == nil {
			return nil, model.Errorf(model.KindInvalid, "missing retention")
		}
		return none(cb.ClientBackupRetention(ctx, *v.Retention))
	})
}

func (c Client) ClientBackupOverview(ctx context.Context, refresh bool) (model.ClientBackupOverview, error) {
	var out model.ClientBackupOverview
	err := c.call(ctx, "client_backup.status", Args{ClientBackup: &ClientBackupArgs{Refresh: refresh}}, &out)
	return out, err
}
func (c Client) ClientBackupInit(ctx context.Context) error {
	return c.call(ctx, "client_backup.init", Args{ClientBackup: &ClientBackupArgs{}}, nil)
}
func (c Client) ClientBackupServer(ctx context.Context, action string) error {
	return c.call(ctx, "client_backup.server", Args{ClientBackup: &ClientBackupArgs{Action: action}}, nil)
}
func (c Client) ClientBackupCreate(ctx context.Context, name, osName string) (model.ClientBackupCreated, error) {
	var out model.ClientBackupCreated
	err := c.call(ctx, "client_backup.create", Args{ClientBackup: &ClientBackupArgs{Name: name, OS: osName}}, &out)
	return out, err
}
func (c Client) ClientBackupPassword(ctx context.Context, name string) (model.ClientBackupCreated, error) {
	var out model.ClientBackupCreated
	err := c.call(ctx, "client_backup.password", Args{ClientBackup: &ClientBackupArgs{Name: name}}, &out)
	return out, err
}
func (c Client) ClientBackupLock(ctx context.Context, name string) error {
	return c.call(ctx, "client_backup.lock", Args{ClientBackup: &ClientBackupArgs{Name: name}}, nil)
}
func (c Client) ClientBackupDelete(ctx context.Context, name string, deleteSnapshots bool, confirm string) error {
	return c.call(ctx, "client_backup.delete", Args{ClientBackup: &ClientBackupArgs{Name: name, DeleteSnapshots: deleteSnapshots, Confirm: confirm}}, nil)
}
func (c Client) ClientBackupRetention(ctx context.Context, r model.ClientRetention) error {
	return c.call(ctx, "client_backup.retention", Args{ClientBackup: &ClientBackupArgs{Retention: &r}}, nil)
}
func (c Client) ClientBackupSetup(ctx context.Context, name, osName string) (model.ClientBackupSetup, error) {
	var out model.ClientBackupSetup
	err := c.call(ctx, "client_backup.setup", Args{ClientBackup: &ClientBackupArgs{Name: name, OS: osName}}, &out)
	return out, err
}
