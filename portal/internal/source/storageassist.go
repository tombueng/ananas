package source

import (
	"context"
	"log"
	"time"

	"nasportal/internal/priv"
	"nasportal/internal/storageassist"
)

var _ priv.StorageAssistBackend = (*Live)(nil)

// runStorageAssistStatus refreshes the Pulse status file until ctx ends (read-only).
// The file is written while the assistant is on or the volume has two or more
// devices (a RAID to watch); a single-disk volume with the assistant off gets none.
func (l *Live) runStorageAssistStatus(ctx context.Context) {
	c := l.cfg.StorageAssist
	if c.StatusFile == "" {
		return
	}
	iv := time.Duration(c.Interval) * time.Second
	failed := false
	for {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		st, err := l.StorageAssistStatus(cctx)
		cancel()
		if err == nil && (c.Enabled || (st.Available && len(st.Devices) >= 2)) {
			err = storageassist.WriteStatus(c.StatusFile, st, time.Now())
		}
		if err != nil && !failed {
			failed = true
			log.Printf("storage assistant: status file %s: %v", c.StatusFile, err)
		} else if err == nil {
			failed = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(iv):
		}
	}
}
