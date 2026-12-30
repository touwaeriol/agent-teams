package shim

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fakeChrome(t *testing.T, script string) Options {
	t.Helper()
	dir, err := os.MkdirTemp("", "shim") // t.TempDir is too long for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, d := range []string{"run", "p"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	chrome := filepath.Join(dir, "chrome")
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return Options{Root: dir, DataDir: dir, Chrome: chrome, ProxyAddr: "127.0.0.1:0", CDPPort: "1"}
}

func TestArgs(t *testing.T) {
	o := fakeChrome(t, `echo "Chromium 140.0.7339.80 built on Debian"`)
	args, err := o.args(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--headless=new", "--proxy-bypass-list=<-loopback>", "--proxy-server=http://127.0.0.1:0",
		"--disable-features=HttpsFirstBalancedModeAutoEnable"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %q", want, args)
		}
	}
	if joined := strings.Join(args, " "); strings.Contains(joined, "--lang") || strings.Contains(joined, "--user-agent") {
		t.Errorf("options that were not asked for: %q", args)
	}
	o.Lang, o.Size, o.Mobile = "zh-CN", "390,844", true
	args, err = o.args(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--lang=zh-CN", "--accept-lang=zh-CN", "--window-size=390,844", "--touch-events=enabled"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %q", want, args)
		}
	}
	if !strings.Contains(strings.Join(args, " "), "Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile") {
		t.Errorf("mobile user agent: %q", args)
	}
}

func TestRunEndsWithChrome(t *testing.T) {
	o := fakeChrome(t, "echo no usable sandbox >&2; exit 3")
	lock := filepath.Join(o.DataDir, "p", "SingletonLock")
	if err := os.Symlink("oldhost-1", lock); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	err := Run(t.Context(), o, &stderr)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(stderr.String(), "no usable sandbox") {
		t.Errorf("Chrome's own message is lost: %q", stderr.String())
	}
	if _, err := os.Lstat(lock); err == nil {
		t.Error("the lock of the killed Chrome is still there")
	}
}

func TestRunStopsChromeGently(t *testing.T) {
	o := fakeChrome(t, `trap 'echo saved > "$(dirname "$0")/saved"; exit 0' TERM; touch "$(dirname "$0")/up"; while :; do sleep 0.05; done`)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, o, &bytes.Buffer{}) }()
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(o.DataDir, "up")); err == nil {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("chrome not started")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(o.DataDir, "saved")); err != nil {
		t.Error("Chrome had no chance to save its profile")
	}
}

func TestForward(t *testing.T) {
	o := fakeChrome(t, "")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, o.CDPPort, _ = net.SplitHostPort(l.Addr().String())
	if err := o.forward(); err != nil {
		t.Fatal(err)
	}
	go func() {
		if c, err := l.Accept(); err == nil {
			_, _ = c.Write([]byte("chrome"))
			c.Close()
		}
	}()
	c, err := net.Dial("unix", filepath.Join(o.Root, CDPSocket))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	buf := make([]byte, 16)
	if n, _ := c.Read(buf); string(buf[:n]) != "chrome" {
		t.Errorf("got %q", buf[:n])
	}
}
