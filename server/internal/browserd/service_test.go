package browserd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestContainerIsIsolated(t *testing.T) {
	b := newBench(t)
	info := b.open(t, "br_1", `{"profile":"p-7","lang":"zh-CN","tz":"Asia/Shanghai","width":390,"height":844,"mobile":true,"proxy":"http://u:hunter2@proxy.example:3128"}`)
	if info.Phase != phaseLive {
		t.Errorf("%+v", info)
	}
	raw := b.docker.created[0]
	if strings.Contains(raw, "hunter2") || strings.Contains(raw, "proxy.example") {
		t.Error("the proxy got into the container's parameters")
	}
	var got containerSpec
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	h := got.HostConfig
	if h.NetworkMode != "none" || !h.ReadonlyRootfs || !h.Init || h.Memory != 2<<30 || h.MemorySwap != 2<<30 || h.NanoCpus != 1e9 || h.PidsLimit != 512 ||
		h.OomScoreAdj != 500 || h.CpuShares != 256 || h.BlkioDeviceWriteBps != nil {
		t.Errorf("%+v", h)
	}
	if !slices.Equal(h.CapDrop, []string{"ALL"}) || h.SecurityOpt[0] != "no-new-privileges" || !strings.HasPrefix(h.SecurityOpt[1], `seccomp={"defaultAction": "SCMP_ACT_ERRNO"`) {
		t.Errorf("%v %.60q", h.CapDrop, h.SecurityOpt)
	}
	want := []mount{volume("agent-teams-browser-sock", "/s", "browsers/br_1"), volume("agent-teams-browser-data", "/data", "profiles/p-7")}
	if !slices.Equal(h.Mounts, want) {
		t.Errorf("mounts %+v", h.Mounts)
	}
	if got.User != "10001:10001" || !slices.Equal(got.Env, []string{"TZ=Asia/Shanghai", "BROWSER_LANG=zh-CN", "BROWSER_SIZE=390,844", "BROWSER_MOBILE=1"}) {
		t.Errorf("%s %v", got.User, got.Env)
	}
	if e, _ := b.egress.browser("br_1"); e.Proxy != "http://u:hunter2@proxy.example:3128" || !b.egress.last().NetworksOK {
		t.Errorf("egress was told %+v", b.egress.last())
	}
}

func TestThrowawayProfileIsInMemory(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	var got containerSpec
	if err := json.Unmarshal([]byte(b.docker.created[0]), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.HostConfig.Mounts) != 1 || got.HostConfig.Tmpfs["/data"] == "" {
		t.Errorf("%+v", got.HostConfig)
	}
}

func TestLifecycle(t *testing.T) {
	b := newBench(t)
	first := b.open(t, "br_1", `{}`)
	if again := b.open(t, "br_1", `{}`); !again.StartedAt.Equal(first.StartedAt) || len(b.docker.created) != 1 {
		t.Error("PUT is not idempotent")
	}
	_, list := b.do(t, "GET", "/browsers", "")
	if !strings.Contains(list, `"id":"br_1","phase":"live"`) || !strings.Contains(list, `"mem":700`) {
		t.Error(list)
	}
	for range 2 {
		if code, body := b.do(t, "DELETE", "/browsers/br_1", ""); code != 204 {
			t.Fatalf("%d %s", code, body)
		}
	}
	if len(b.docker.names()) != 0 || exists(b.browserDir("br_1")) {
		t.Error("something is left")
	}
	if _, ok := b.egress.browser("br_1"); ok {
		t.Error("its way out is still open")
	}
	if _, list := b.do(t, "GET", "/browsers", ""); list != "[]\n" {
		t.Error(list)
	}
}

func TestLimitHoldsUnderConcurrency(t *testing.T) {
	b := newBench(t, func(c *Config) { c.Max = 3 })
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			code, body := b.do(t, "PUT", fmt.Sprintf("/browsers/br_%d", i), `{}`)
			if code == 409 && !strings.Contains(body, `"code":"full"`) {
				t.Error(body)
			}
			mu.Lock()
			codes[code]++
			mu.Unlock()
		})
	}
	wg.Wait()
	if codes[200] != 3 || codes[409] != 9 || b.docker.peak != 3 {
		t.Errorf("%v, at most %d containers", codes, b.docker.peak)
	}
}

func TestConcurrentPutsOfOneBrowser(t *testing.T) {
	b := newBench(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if code, body := b.do(t, "PUT", "/browsers/br_1", `{}`); code != 200 {
				t.Errorf("%d %s", code, body)
			}
		})
	}
	wg.Wait()
	if len(b.docker.created) != 1 {
		t.Errorf("%d containers", len(b.docker.created))
	}
}

func TestStuckContainerKeepsItsPlace(t *testing.T) {
	b := newBench(t, func(c *Config) { c.Max = 1 })
	b.open(t, "br_1", `{}`)
	b.docker.mu.Lock()
	b.docker.stuck = true
	b.docker.mu.Unlock()
	b.mu.Lock()
	b.beginClose(b.browsers["br_1"], "test")
	b.mu.Unlock()
	if code, body := b.do(t, "PUT", "/browsers/br_2", `{}`); code != 409 {
		t.Errorf("%d %s", code, body)
	}
}

func TestProfiles(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{"profile":"p-1"}`)
	saved := filepath.Join(b.profileDir("p-1"), "Cookies")
	if err := os.WriteFile(saved, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, body := b.do(t, "PUT", "/browsers/br_2", `{"profile":"p-1"}`); code != 409 || !strings.Contains(body, "profile_busy") {
		t.Errorf("%d %s", code, body)
	}
	b.do(t, "DELETE", "/browsers/br_1", "")
	if !exists(saved) {
		t.Fatal("closing deleted the profile")
	}
	b.open(t, "br_2", `{"profile":"p-1"}`) // deleting the profile closes it
	for range 2 {
		if code, body := b.do(t, "DELETE", "/profiles/p-1", ""); code != 204 {
			t.Errorf("%d %s", code, body)
		}
	}
	if exists(b.profileDir("p-1")) || b.has("br_2") {
		t.Error("the profile is still there")
	}
	if left, _ := os.ReadDir(b.trashDir()); len(left) != 0 {
		t.Errorf("trash: %v", left)
	}
}

func TestInvalidRequests(t *testing.T) {
	b := newBench(t)
	for _, c := range [][3]string{
		{"PUT", "/browsers/..%2f..%2fetc", `{}`}, {"PUT", "/browsers/br_a.b", `{}`}, {"PUT", "/browsers/1", `{}`}, {"PUT", "/browsers/br_1", `nope`},
		{"PUT", "/browsers/br_1", `{"profile":"../x"}`}, {"PUT", "/browsers/br_1", `{"profile":"p-"}`}, {"PUT", "/browsers/br_1", `{"profile":"p-a/b"}`},
		{"PUT", "/browsers/br_1", `{"lang":"zh --no-sandbox"}`}, {"PUT", "/browsers/br_1", `{"tz":"../../etc/passwd"}`}, {"PUT", "/browsers/br_1", `{"width":800}`},
		{"PUT", "/browsers/br_1", `{"width":99999,"height":800}`}, {"PUT", "/browsers/br_1", `{"proxy":"ftp://u:hunter2@h"}`}, {"PUT", "/browsers/br_1", `{"proxy":"http://u:hunter2@[h"}`},
		{"DELETE", "/browsers/%2e%2e", ``}, {"DELETE", "/profiles/..%2f..", ``}, {"DELETE", "/profiles/x", ``}, {"GET", "/browsers/br_1/files/..%2fup", ``}, {"DELETE", "/browsers/br_1/files/a.b", ``},
	} {
		if code, body := b.do(t, c[0], c[1], c[2]); code != 400 || strings.Contains(body, "hunter2") {
			t.Errorf("%v: %d %s", c, code, body)
		}
	}
	if len(b.docker.created) != 0 {
		t.Error("a container was created")
	}
}

func TestFailedStartLeavesNothing(t *testing.T) {
	b := newBench(t)
	b.docker.noChrome = true
	if code, body := b.do(t, "PUT", "/browsers/br_1", `{}`); code != 502 || !strings.Contains(body, "start_failed") {
		t.Errorf("%d %s", code, body)
	}
	eventually(t, "everything removed", func() bool {
		return !b.has("br_1") && len(b.docker.names()) == 0 && !exists(b.browserDir("br_1"))
	})
	b.docker.noChrome = false
	b.open(t, "br_1", `{}`)
}

func TestCrashedBrowser(t *testing.T) {
	b := newBench(t, func(c *Config) { c.Max = 1 })
	b.open(t, "br_1", `{"profile":"p-1"}`)
	b.docker.kill("agent-teams-browser-br_1")
	if _, list := b.do(t, "GET", "/browsers", ""); !strings.Contains(list, `"phase":"failed"`) {
		t.Error(list)
	}
	if code, _ := b.do(t, "GET", "/browsers/br_1/cdp", ""); code != 404 {
		t.Errorf("cdp of a crashed browser: %d", code)
	}
	// It takes no place, and its profile can be opened again at once.
	b.open(t, "br_2", `{"profile":"p-1"}`)
	if names := b.docker.names(); !slices.Equal(names, []string{"agent-teams-browser-br_2"}) {
		t.Errorf("%v", names)
	}
	b.docker.kill("agent-teams-browser-br_2")
	b.sweep(b.ctx)
	b.mu.Lock()
	b.browsers["br_2"].failedAt = time.Now().Add(-keepFailed)
	b.mu.Unlock()
	b.sweep(b.ctx)
	eventually(t, "crashed browser reaped", func() bool { return len(b.docker.names()) == 0 && !b.has("br_2") })
}

func TestRestartTakesOver(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{"profile":"p-1"}`)
	b.open(t, "br_2", `{"proxy":"socks5h://u:p@proxy.example"}`)
	b.docker.mu.Lock()
	b.docker.containers["stray"] = &fakeContainer{container: container{ID: "stray", State: "running", Labels: map[string]string{labelService: b.cfg.Name}}}
	b.docker.containers["other"] = &fakeContainer{container: container{ID: "other", State: "running", Labels: map[string]string{labelService: "other-service", labelID: "br_9"}}}
	b.docker.mu.Unlock()
	if err := os.MkdirAll(b.browserDir("br_old"), 0o700); err != nil {
		t.Fatal(err)
	}
	b.restart(t)
	b.sweep(b.ctx)
	names := b.docker.names()
	slices.Sort(names)
	if !slices.Equal(names, []string{"agent-teams-browser-br_1", "agent-teams-browser-br_2", "other"}) {
		t.Errorf("containers %v", names)
	}
	if exists(b.browserDir("br_old")) || !exists(b.browserDir("br_1")) {
		t.Error("wrong directories removed")
	}
	if code, _ := b.do(t, "PUT", "/browsers/br_3", `{"profile":"p-1"}`); code != 409 {
		t.Errorf("the profile is forgotten: %d", code)
	}
	// The proxy is only in memory: until it is given again nothing may go out directly.
	if _, err := b.syncEgress(b.ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := b.egress.browser("br_2"); !e.Blocked {
		t.Error("br_2 would go out without its proxy")
	}
	started := len(b.docker.created)
	if info := b.open(t, "br_2", `{}`); info.Phase != phaseFailed {
		t.Error("the control plane is not told")
	}
	if code, body := b.do(t, "GET", "/browsers/br_2/cdp", ""); code != 404 || !strings.Contains(body, `"code":"not_running"`) {
		t.Errorf("%d %s", code, body)
	}
	if info := b.open(t, "br_2", `{"proxy":"socks5h://u:p@proxy.example"}`); info.Phase != phaseLive || len(b.docker.created) != started {
		t.Errorf("%+v, %d new containers", info, len(b.docker.created)-started)
	}
	if e, _ := b.egress.browser("br_2"); e.Blocked || e.Proxy == "" {
		t.Errorf("%+v", e)
	}
}

func TestSilentControlPlane(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	silent := func() {
		b.mu.Lock()
		b.lastBeat = time.Now().Add(-b.cfg.Heartbeat)
		b.mu.Unlock()
	}
	silent()
	b.do(t, "GET", "/healthz", "")
	b.sweep(b.ctx)
	if !b.live("br_1") {
		t.Fatal("closed although the control plane is there")
	}
	silent()
	b.do(t, "GET", "/livez", "") // the container's health check
	b.sweep(b.ctx)
	eventually(t, "all closed", func() bool { return len(b.docker.names()) == 0 })
}

func TestNetworksReachTheProxy(t *testing.T) {
	b := newBench(t)
	b.work.Go(b.keepEgress)
	has := func(subnet string) bool {
		for _, n := range b.egress.last().Networks {
			if n.String() == subnet {
				return b.egress.last().NetworksOK
			}
		}
		return false
	}
	eventually(t, "first state", func() bool { return has("172.42.0.0/16") })
	b.docker.setSubnets("172.42.0.0/16", "172.45.0.0/16")
	b.docker.events <- `{"Type":"network","Action":"create"}`
	start := time.Now()
	eventually(t, "new network", func() bool { return has("172.45.0.0/16") })
	if time.Since(start) > sweepEvery/2 {
		t.Error("the event was not used")
	}
	// The stream breaks, and a network appears while nobody listens.
	b.docker.setSubnets("172.42.0.0/16", "172.46.0.0/16")
	start = time.Now()
	b.docker.streamEnd <- struct{}{}
	eventually(t, "network made during the break", func() bool { return has("172.46.0.0/16") })
	if time.Since(start) > sweepEvery/2 {
		t.Error("not read again after the stream came back")
	}
	b.docker.setSubnets()
	b.docker.events <- `{"Type":"network","Action":"destroy"}`
	eventually(t, "everything denied", func() bool { return !b.egress.last().NetworksOK })
}

func TestLoadConfig(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c, err := LoadConfig("/run/x", env(map[string]string{"BROWSER_IMAGE": "i", "BROWSER_MAX": "4", "BROWSER_CPUS": "0.5"}))
	if err != nil || c.Max != 4 || c.CPUs != 0.5 || c.MemoryMB != 2048 || c.Heartbeat != 30*time.Minute {
		t.Errorf("%+v %v", c, err)
	}
	for _, bad := range []map[string]string{{}, {"BROWSER_IMAGE": "i", "BROWSER_MAX": "0"}, {"BROWSER_IMAGE": "i", "BROWSER_MEMORY_MB": "2g"}, {"BROWSER_IMAGE": "i", "BROWSER_CPUS": "NaN"}} {
		if _, err := LoadConfig("/run/x", env(bad)); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestProxyOfARunningBrowserIsFixed(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	b.open(t, "br_2", `{"proxy":"http://proxy.example"}`)
	for _, id := range []string{"br_1", "br_2"} {
		code, body := b.do(t, "PUT", "/browsers/"+id, `{"proxy":"http://u:hunter2@other.example"}`)
		if code != 409 || !strings.Contains(body, `"code":"proxy_fixed"`) || strings.Contains(body, "hunter2") {
			t.Errorf("%s: %d %s", id, code, body)
		}
	}
	b.open(t, "br_2", `{"proxy":"http://proxy.example"}`)
	b.restart(t)
	if _, err := b.syncEgress(b.ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := b.egress.browser("br_1"); e.Proxy != "" || e.Blocked {
		t.Errorf("br_1 never had a proxy: %+v", e)
	}
	if e, _ := b.egress.browser("br_2"); !e.Blocked {
		t.Errorf("br_2 goes out directly: %+v", e)
	}
}

func TestReopeningRacesWithStrayRemoval(t *testing.T) {
	b := newBench(t)
	for i := range 40 {
		id := fmt.Sprintf("br_%d", i)
		if err := os.MkdirAll(b.browserDir(id), 0o700); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(b.removeStrayDirs)
		wg.Go(func() { b.open(t, id, `{}`) })
		wg.Wait()
		if !exists(filepath.Join(b.browserDir(id), downloadDir)) {
			t.Fatal("the directory of a running browser was removed")
		}
		b.do(t, "DELETE", "/browsers/"+id, "")
	}
	eventually(t, "trash emptied", func() bool { left, _ := os.ReadDir(b.strayDir()); return len(left) == 0 })
}
