// Package chronik talks to ananas-chronik, the history database of the NAS
// (HTTP over a Unix socket). Access to the socket is full access, so the
// portal only forwards a fixed set of endpoints and checked parameters.
package chronik

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// maxResponse bounds what is read from the service.
const maxResponse = 8 << 20

// Reasons why the service cannot be used.
const (
	Off         = "off"         // [chronik] socket = ""
	Missing     = "missing"     // no socket: not installed or not running
	Denied      = "denied"      // the web user is not in the group ananas-chronik
	Unreachable = "unreachable" // socket there, but no answer
)

// Unavailable is returned when the service cannot be asked at all.
type Unavailable struct{ Reason string }

func (u Unavailable) Error() string { return "history service not available (" + u.Reason + ")" }

// Response is the service's answer, passed on unchanged.
type Response struct {
	Status int
	Body   []byte
}

// Client asks the service on Socket.
type Client struct {
	Socket  string
	Timeout time.Duration // default 15 s
}

// do sends one request as it is; endpoint is the part below /v1/.
func (c Client) do(ctx context.Context, method, endpoint string, query url.Values, body []byte) (Response, error) {
	if c.Socket == "" {
		return Response{}, Unavailable{Off}
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr := &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", c.Socket)
		}}
	defer tr.CloseIdleConnections()
	u := url.URL{Scheme: "http", Host: "chronik", Path: "/v1/" + endpoint, RawQuery: query.Encode()}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return Response{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return Response{}, Unavailable{reason(err)}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return Response{}, Unavailable{Unreachable}
	}
	if len(b) > maxResponse {
		return Response{}, errors.New("history service: answer too large")
	}
	return Response{Status: resp.StatusCode, Body: b}, nil
}

func reason(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOENT):
		return Missing
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return Denied
	}
	return Unreachable
}
