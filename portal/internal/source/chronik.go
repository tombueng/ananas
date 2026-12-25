package source

import (
	"context"
	"net/url"

	"nasportal/internal/chronik"
)

// ChronikSource is the history database (ananas-chronik). The web process
// talks to its socket itself (group ananas-chronik), not through the root
// helper.
type ChronikSource interface {
	// Chronik sends one request to /v1/<endpoint>; the caller checks
	// endpoint, query and body. chronik.Unavailable = service not there.
	Chronik(ctx context.Context, method, endpoint string, query url.Values, body []byte) (chronik.Response, error)
}

func (l *Live) Chronik(ctx context.Context, method, endpoint string, query url.Values, body []byte) (chronik.Response, error) {
	return chronik.Client{Socket: l.cfg.Chronik.Socket}.Do(ctx, method, endpoint, query, body)
}
