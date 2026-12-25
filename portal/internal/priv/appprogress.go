package priv

// Progress counters of apps (package appprogress). Helper operation
// app_progress.list reads fixed SELECT queries through
// `docker exec <container> psql ...`; the caller sends no input. Only apps of
// the catalogue with a [progress] table and the built-in list (Immich) are
// asked, and only while a container of the compose project runs.

import (
	"context"
	"sync"
	"time"

	"nasportal/internal/appprogress"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// AppProgressBackend is implemented by the helper client, the root helper and the demo source.
type AppProgressBackend interface {
	AppProgress(ctx context.Context) (model.AppProgressList, error)
}

var (
	_ AppProgressBackend = (*Direct)(nil)
	_ AppProgressBackend = Client{}
)

// appProgressState lives inside Direct.
type appProgressState struct {
	once sync.Once
	r    *appprogress.Reader
	// tests: fake program runner and container list
	run        sysexec.Cmd
	containers func(ctx context.Context) ([]model.Container, error)
}

func (d *Direct) progressReader() *appprogress.Reader {
	st := &d.progress
	st.once.Do(func() {
		run, cts := st.run, st.containers
		if run == nil {
			run = d.run
		}
		if cts == nil {
			cts = d.docker.List
		}
		st.r = &appprogress.Reader{Run: run, Containers: cts}
	})
	return st.r
}

func (d *Direct) AppProgress(ctx context.Context) (model.AppProgressList, error) {
	if !d.cfg.AppProgress.Enabled {
		return model.AppProgressList{Apps: []model.AppProgress{}}, nil
	}
	r := d.progressReader()
	r.TTL = time.Duration(d.cfg.AppProgress.CacheSeconds) * time.Second
	return r.Read(ctx, d.catalogMgr().ProgressEntries(), appprogress.Builtin()), nil
}

func init() {
	adminOps["app_progress.list"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.AppProgress(ctx)
	}}
}

func (c Client) AppProgress(ctx context.Context) (model.AppProgressList, error) {
	return callT[model.AppProgressList](c, ctx, "app_progress.list", nil)
}
