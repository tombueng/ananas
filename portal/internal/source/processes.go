package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/processes"
)

var _ priv.ProcessBackend = (*Live)(nil)

func (l *Live) processHelper() (priv.ProcessBackend, error) {
	if b, ok := l.priv.(priv.ProcessBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the task manager actions are not available in this setup")
}

// ProzessSignal ends a process through the root helper (task manager).
func (l *Live) ProcessSignal(ctx context.Context, a priv.ProcessArgs) error {
	b, err := l.processHelper()
	if err != nil {
		return err
	}
	return b.ProcessSignal(ctx, a)
}

// ProzessEinheit restarts or stops a systemd service through the helper.
func (l *Live) ProcessUnit(ctx context.Context, a priv.ProcessArgs) error {
	b, err := l.processHelper()
	if err != nil {
		return err
	}
	return b.ProcessUnit(ctx, a)
}

// ProzessNice changes the priority through the helper.
func (l *Live) ProcessNice(ctx context.Context, a priv.ProcessArgs) error {
	b, err := l.processHelper()
	if err != nil {
		return err
	}
	return b.ProcessNice(ctx, a)
}

// ProzessIO: I/O and open files per process (helper, root).
func (l *Live) ProcessIO(ctx context.Context) (map[int]processes.ProcIO, error) {
	b, err := l.processHelper()
	if err != nil {
		return nil, err
	}
	return b.ProcessIO(ctx)
}

// ProzessDetail: details of one process (helper, root).
func (l *Live) ProcessDetail(ctx context.Context, pid int) (processes.Detail, error) {
	b, err := l.processHelper()
	if err != nil {
		return processes.Detail{}, err
	}
	return b.ProcessDetail(ctx, pid)
}
