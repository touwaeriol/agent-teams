package browsers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/coder/websocket"
)

// Names in the directory shared with the browser service (AGENT_TEAMS_BROWSER_DIR).
const (
	ServiceSocket  = "browserd.sock" // the browser service's API
	LoopbackSocket = "loopback.sock" // the console's: localhost requests of the browsers' pages
)

// Client is the browser service behind its unix socket.
type Client struct {
	path string
	http *http.Client
}

var _ Service = (*Client)(nil)

// NewClient returns the browser service of the shared directory; it need not be there yet.
func NewClient(dir string) *Client {
	path := filepath.Join(dir, ServiceSocket)
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
	return &Client{path: path, http: &http.Client{Transport: &http.Transport{DialContext: dial, IdleConnTimeout: time.Minute}}}
}

// serviceErrors are the codes of the service's JSON errors that callers tell apart.
var serviceErrors = map[string]error{"full": ErrFull, "disk_low": ErrDiskLow, "not_running": ErrNotRunning, "not_found": ErrNotFound}

// do sends a request; the caller closes the body of a successful answer.
func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://browserd"+path, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var long *http.MaxBytesError
		if errors.As(err, &long) { // the caller's body, not the service
			return nil, long
		}
		return nil, ErrUnavailable
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	return nil, serviceError(resp)
}

// ServiceError is a refusal of the browser service that has no error of its own here.
type ServiceError struct {
	Status       int
	Code, Detail string
}

func (e *ServiceError) Error() string {
	return fmt.Sprintf("browser service: %d %s: %s", e.Status, e.Code, e.Detail)
}

func serviceError(resp *http.Response) error {
	var e struct{ Code, Detail string }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	if known := serviceErrors[e.Code]; known != nil {
		return known
	}
	return &ServiceError{resp.StatusCode, e.Code, e.Detail}
}

// call is do for answers that are JSON (out) or nothing (nil).
func (c *Client) call(ctx context.Context, method, path string, body io.Reader, out any) error {
	resp, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func browserPath(id string, more ...string) string {
	p := "/browsers/" + url.PathEscape(id)
	for _, m := range more {
		p += "/" + url.PathEscape(m)
	}
	return p
}

// Healthy implements Service.
func (c *Client) Healthy(ctx context.Context) error {
	if _, err := os.Stat(c.path); err != nil {
		return ErrUnavailable
	}
	if err := c.call(ctx, http.MethodGet, "/healthz", nil, nil); err != nil {
		return ErrUnavailable
	}
	return nil
}

// List implements Service.
func (c *Client) List(ctx context.Context) ([]Instance, error) {
	var out []Instance
	err := c.call(ctx, http.MethodGet, "/browsers", nil, &out)
	return out, err
}

// Start implements Service; it returns once Chrome answers.
func (c *Client) Start(ctx context.Context, id string, s Spec) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPut, browserPath(id), bytes.NewReader(raw), nil)
}

// Stop implements Service.
func (c *Client) Stop(ctx context.Context, id string) error {
	return ignoreGone(c.call(ctx, http.MethodDelete, browserPath(id), nil, nil))
}

// DeleteProfile implements Service.
func (c *Client) DeleteProfile(ctx context.Context, profile string) error {
	return ignoreGone(c.call(ctx, http.MethodDelete, "/profiles/"+url.PathEscape(profile), nil, nil))
}

func ignoreGone(err error) error {
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrNotRunning) {
		return nil
	}
	return err
}

// CDP implements Service.
func (c *Client) CDP(ctx context.Context, id string) (*websocket.Conn, error) {
	conn, resp, err := websocket.Dial(ctx, "ws://browserd"+browserPath(id, "cdp"),
		&websocket.DialOptions{HTTPClient: c.http, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if resp != nil && resp.StatusCode >= 300 {
			return nil, serviceError(resp)
		}
		return nil, ErrUnavailable
	}
	conn.SetReadLimit(MaxMessage)
	return conn, nil
}

// Upload implements Service.
func (c *Client) Upload(ctx context.Context, id, name string, r io.Reader) (string, error) {
	var out UploadedFile
	err := c.call(ctx, http.MethodPost, browserPath(id, "files")+"?name="+url.QueryEscape(name), r, &out)
	return out.Path, err
}

// Download implements Service.
func (c *Client) Download(ctx context.Context, id, guid string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, browserPath(id, "files", guid), nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// DeleteDownload implements Service.
func (c *Client) DeleteDownload(ctx context.Context, id, guid string) error {
	return ignoreGone(c.call(ctx, http.MethodDelete, browserPath(id, "files", guid), nil, nil))
}
