package browserd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

// dockerAPI is the first version with volume-subpath mounts (Docker 26).
const dockerAPI = "/v1.45"

// docker is the few Docker Engine calls browserd needs.
type docker struct{ http *http.Client }

func newDocker(socket string) *docker { return &docker{http: sock.Client(socket)} }

type dockerError struct {
	status  int
	message string
}

func (e *dockerError) Error() string { return fmt.Sprintf("docker: %d %s", e.status, e.message) }

func isDockerStatus(err error, status int) bool {
	var e *dockerError
	return errors.As(err, &e) && e.status == status
}

func (d *docker) send(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	var payload io.Reader // Docker refuses to start a container when there is a body
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+dockerAPI+path+"?"+q.Encode(), payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 400 {
		return resp, nil
	}
	defer resp.Body.Close()
	e := struct{ Message string }{}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	return nil, &dockerError{status: resp.StatusCode, message: e.Message}
}

func (d *docker) call(ctx context.Context, method, path string, q url.Values, body, out any) error {
	resp, err := d.send(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func filters(f map[string][]string) url.Values {
	raw, _ := json.Marshal(f)
	return url.Values{"filters": {string(raw)}}
}

type container struct {
	ID      string `json:"Id"`
	Labels  map[string]string
	State   string // created, running, exited...
	Created int64
}

func (d *docker) containers(ctx context.Context, label string) ([]container, error) {
	q := filters(map[string][]string{"label": {label}})
	q.Set("all", "1")
	var out []container
	return out, d.call(ctx, http.MethodGet, "/containers/json", q, nil, &out)
}

func (d *docker) run(ctx context.Context, name string, spec containerSpec) error {
	if err := d.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, spec, nil); err != nil {
		return err
	}
	return d.call(ctx, http.MethodPost, "/containers/"+name+"/start", nil, nil, nil)
}

func (d *docker) running(ctx context.Context, name string) (bool, error) {
	var out struct{ State struct{ Running bool } }
	err := d.call(ctx, http.MethodGet, "/containers/"+name+"/json", nil, nil, &out)
	return out.State.Running, err
}

// remove stops a container, killing it after grace, and deletes it.
func (d *docker) remove(ctx context.Context, name string, grace time.Duration) error {
	err := d.call(ctx, http.MethodPost, "/containers/"+name+"/stop", url.Values{"t": {strconv.Itoa(int(grace.Seconds()))}}, nil, nil)
	if err != nil && !isDockerStatus(err, http.StatusNotFound) {
		return err
	}
	err = d.call(ctx, http.MethodDelete, "/containers/"+name, url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
	if isDockerStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// containerStats is what a container uses.
type containerStats struct {
	memory  int64 // without the reclaimable file cache, as `docker stats` shows it
	written int64 // bytes written to disk since it started
}

func (d *docker) stats(ctx context.Context, name string) (containerStats, error) {
	var out struct {
		Memory struct {
			Usage int64 `json:"usage"`
			Stats struct {
				InactiveFile int64 `json:"inactive_file"`
			} `json:"stats"`
		} `json:"memory_stats"`
		Blkio struct {
			Bytes []struct {
				Op    string `json:"op"`
				Value int64  `json:"value"`
			} `json:"io_service_bytes_recursive"`
		} `json:"blkio_stats"`
	}
	err := d.call(ctx, http.MethodGet, "/containers/"+name+"/stats", url.Values{"stream": {"0"}, "one-shot": {"1"}}, nil, &out)
	st := containerStats{memory: max(0, out.Memory.Usage-out.Memory.Stats.InactiveFile)}
	for _, b := range out.Blkio.Bytes {
		if strings.EqualFold(b.Op, "write") {
			st.written += b.Value
		}
	}
	return st, err
}

// networks lists the subnets of every Docker network. One it cannot read is an error: callers deny
// everything rather than miss it.
func (d *docker) networks(ctx context.Context) ([]netip.Prefix, error) {
	var list []struct {
		IPAM struct{ Config []struct{ Subnet string } }
	}
	if err := d.call(ctx, http.MethodGet, "/networks", nil, nil, &list); err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, n := range list {
		for _, c := range n.IPAM.Config {
			p, err := netip.ParsePrefix(c.Subnet)
			if err != nil {
				return nil, fmt.Errorf("docker network subnet %q: %w", c.Subnet, err)
			}
			out = append(out, p.Masked())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("docker reported no network subnets")
	}
	return out, nil
}

// watchNetworks calls changed once it listens, for what happened before, and after every network
// event until the stream ends.
func (d *docker) watchNetworks(ctx context.Context, changed func()) error {
	resp, err := d.send(ctx, http.MethodGet, "/events", filters(map[string][]string{"type": {"network"}}), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	changed()
	for dec := json.NewDecoder(resp.Body); ; {
		var event json.RawMessage
		if err := dec.Decode(&event); err != nil {
			return err
		}
		changed()
	}
}
