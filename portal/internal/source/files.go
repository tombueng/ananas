package source

import (
	"context"
	"net"

	"nasportal/internal/files"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.FileBackend = (*Live)(nil)

// DateiOeffnen starts a file operation of the explorer through the root
// helper (as the logged-in user, see priv/dateien.go).
func (l *Live) FileOpen(ctx context.Context, a files.Job) (*net.UnixConn, error) {
	if b, ok := l.priv.(priv.FileBackend); ok {
		return b.FileOpen(ctx, a)
	}
	return nil, model.Errorf(model.KindUnavailable, "the file explorer is not available in this setup")
}
