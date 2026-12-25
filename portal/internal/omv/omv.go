// Package omv is the placeholder for the OpenMediaVault integration.
//
// Planned: JSON-RPC to omv-engined over its Unix socket
// (/var/run/openmediavault/engined.sock). Only detects whether the socket exists;
// every call returns ErrNotImplemented.
package omv

import (
	"context"
	"errors"
	"os"
)

// ErrNotImplemented is returned by all calls.
var ErrNotImplemented = errors.New("omv: JSON-RPC integration not implemented yet")

// Engine is the interface the portal will use.
type Engine interface {
	// Available reports whether omv-engined is reachable.
	Available() bool
	// Call executes service.method with params and decodes the result into out.
	Call(ctx context.Context, service, method string, params, out any) error
}

// Stub detects the socket but implements no calls.
type Stub struct{ Socket string }

func (s Stub) Available() bool {
	if s.Socket == "" {
		return false
	}
	st, err := os.Stat(s.Socket)
	return err == nil && st.Mode()&os.ModeSocket != 0
}

func (Stub) Call(context.Context, string, string, any, any) error { return ErrNotImplemented }
