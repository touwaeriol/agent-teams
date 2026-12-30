// Package shim is process 1 of a browser container (`atctl browser-shim`): it starts Chrome and
// joins its two TCP ports to the unix sockets browserd and the egress proxy use, the container
// having no network of its own.
package shim

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

// Paths inside the container. Root is the browser's own part of the shared socket volume.
const (
	Root         = "/s"
	CDPSocket    = "run/cdp.sock"
	EgressSocket = "egress.sock"
	DataDir      = "/data"
	Downloads    = "files/down"

	// DownloadDir is the downloadPath for Browser.setDownloadBehavior (allowAndName).
	DownloadDir = Root + "/" + Downloads
)

// Environment variables that configure Chrome.
const (
	EnvLang   = "BROWSER_LANG"
	EnvSize   = "BROWSER_SIZE" // width,height
	EnvMobile = "BROWSER_MOBILE"
)

const (
	startTimeout = 40 * time.Second
	stopTimeout  = 8 * time.Second
)

// Options are what differs between browsers.
type Options struct {
	Root, DataDir, Chrome string
	ProxyAddr, CDPPort    string // where Chrome finds its proxy, and its debugging port on 127.0.0.1
	Lang, Size            string
	Mobile                bool
}

// FromEnv reads the container's environment.
func FromEnv(getenv func(string) string) Options {
	return Options{Root: Root, DataDir: DataDir, Chrome: "chromium",
		ProxyAddr: "127.0.0.1:3128", CDPPort: "9222",
		Lang: getenv(EnvLang), Size: getenv(EnvSize), Mobile: getenv(EnvMobile) == "1"}
}

// Run starts Chrome and returns when it has exited: nil after ctx ended, an error otherwise.
func Run(ctx context.Context, o Options, stderr io.Writer) error {
	args, err := o.args(ctx)
	if err != nil {
		return err
	}
	if err := o.forward(); err != nil {
		return err
	}
	if err := o.unlockProfile(); err != nil {
		return err
	}
	ctx, fail := context.WithCancelCause(ctx)
	defer fail(nil)
	quiet := &startupLog{w: stderr}
	cmd := exec.CommandContext(ctx, o.Chrome, args...)
	cmd.Stderr = quiet
	// SIGTERM lets Chrome write its cookies to the profile.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopTimeout
	if o.Lang != "" {
		cmd.Env = append(os.Environ(), "LANGUAGE="+o.Lang)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if !waitCDP(ctx, o.cdpAddr()) {
			fail(errors.New("chrome did not open its debugging port in time"))
			return
		}
		quiet.started.Store(true)
	}()
	err = cmd.Wait()
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("chrome exited: %v", err)
}

func (o Options) cdpAddr() string { return "127.0.0.1:" + o.CDPPort }

func (o Options) args(ctx context.Context) ([]string, error) {
	args := []string{
		"--headless=new",
		"--remote-debugging-port=" + o.CDPPort,
		"--user-data-dir=" + o.DataDir + "/p",
		"--disk-cache-dir=/tmp/c",
		"--proxy-server=http://" + o.ProxyAddr,
		"--proxy-bypass-list=<-loopback>", // localhost goes through the proxy too
		"--no-first-run",
		// Or Chrome puts a warning page in front of public sites that only speak http.
		"--disable-features=HttpsFirstBalancedModeAutoEnable",
		"--disable-dev-shm-usage",
	}
	if o.Lang != "" {
		args = append(args, "--lang="+o.Lang, "--accept-lang="+o.Lang)
	}
	if o.Size != "" {
		args = append(args, "--window-size="+o.Size)
	}
	if o.Mobile {
		ua, err := mobileUserAgent(ctx, o.Chrome)
		if err != nil {
			return nil, err
		}
		args = append(args, "--touch-events=enabled", "--user-agent="+ua)
	}
	return append(args, "about:blank"), nil
}

var majorVersion = regexp.MustCompile(`\b(\d+)\.\d+\.\d+\.\d+\b`)

// mobileUserAgent is Chrome for Android's (reduced) user agent with this Chrome's version.
func mobileUserAgent(ctx context.Context, chrome string) (string, error) {
	out, err := exec.CommandContext(ctx, chrome, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("chrome --version: %w", err)
	}
	m := majorVersion.FindSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("no version in %q", strings.TrimSpace(string(out)))
	}
	return fmt.Sprintf("Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%s.0.0.0 Mobile Safari/537.36", m[1]), nil
}

func (o Options) forward() error {
	proxy, err := net.Listen("tcp", o.ProxyAddr)
	if err != nil {
		return err
	}
	cdp, err := sock.Listen(o.Root+"/"+CDPSocket, 0o600)
	if err != nil {
		return err
	}
	go sock.Forward(proxy, func() (net.Conn, error) { return net.Dial("unix", o.Root+"/"+EgressSocket) })
	go sock.Forward(cdp, func() (net.Conn, error) { return net.Dial("tcp", o.cdpAddr()) })
	return nil
}

// unlockProfile removes the lock of a Chrome that was killed: it names the old container's host,
// so Chrome would refuse to start. browserd never runs two browsers on one profile.
func (o Options) unlockProfile() error {
	for _, name := range []string{"SingletonLock", "SingletonCookie", "SingletonSocket"} {
		if err := os.Remove(o.DataDir + "/p/" + name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func waitCDP(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/json/version", nil)
		if resp, err := http.DefaultTransport.RoundTrip(req); err == nil {
			resp.Body.Close()
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// startupLog passes Chrome's messages on until it runs; later ones may contain page addresses.
type startupLog struct {
	w       io.Writer
	started atomic.Bool
}

func (l *startupLog) Write(p []byte) (int, error) {
	if l.started.Load() {
		return len(p), nil
	}
	return l.w.Write(p)
}
