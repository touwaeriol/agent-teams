package browserd

import (
	_ "embed"
	"fmt"
	"path"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// chromeSeccomp is Docker's default profile plus clone, unshare and chroot, which Chrome's own sandbox needs.
//
//go:embed chrome-seccomp.json
var chromeSeccomp string

// BrowserUID is the user of the browser containers (deploy/browser/Dockerfile).
const BrowserUID = 10001

// Labels let a restarted browserd recognise its containers.
const (
	labelService = "agent-teams.browser.service"
	labelID      = "agent-teams.browser"
	labelProfile = "agent-teams.browser.profile"
	labelProxied = "agent-teams.browser.proxied"
)

// containerSpec is the body of POST /containers/create.
type containerSpec struct {
	Image      string
	User       string
	Entrypoint []string
	Cmd        []string
	Env        []string
	Labels     map[string]string
	HostConfig hostConfig
}

type hostConfig struct {
	NetworkMode         string
	Init                bool
	Memory              int64
	MemorySwap          int64
	NanoCpus            int64
	PidsLimit           int64
	CpuShares           int64
	OomScoreAdj         int
	BlkioDeviceWriteBps []deviceRate `json:",omitempty"`
	CapDrop             []string
	SecurityOpt         []string
	ReadonlyRootfs      bool
	Tmpfs               map[string]string
	Mounts              []mount
	LogConfig           logConfig
}

type deviceRate struct {
	Path string
	Rate int64 // bytes per second
}

type mount struct {
	Type          string
	Source        string
	Target        string
	VolumeOptions volumeOptions
}

type volumeOptions struct{ Subpath string }

type logConfig struct {
	Type   string
	Config map[string]string
}

// container is how browser e runs: no network, no capabilities, nothing writable but its own files
// (measured on the production machine, #191).
func (c Config) container(e *entry, s browsers.Spec) containerSpec {
	memory := c.MemoryMB << 20
	spec := containerSpec{
		Image:      c.Image,
		User:       fmt.Sprintf("%d:%d", BrowserUID, BrowserUID),
		Entrypoint: []string{"/atctl"},
		Cmd:        []string{"browser-shim"},
		Env:        env(s),
		Labels:     map[string]string{labelService: c.Name, labelID: e.id, labelProfile: s.Profile},
		HostConfig: hostConfig{
			NetworkMode:    "none",
			Init:           true,
			Memory:         memory,
			MemorySwap:     memory,
			NanoCpus:       int64(c.CPUs * 1e9),
			PidsLimit:      c.PIDs,
			CpuShares:      256, // a quarter of what others get when the machine is busy
			OomScoreAdj:    500, // and the first to go when its memory runs out
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges", "seccomp=" + chromeSeccomp},
			ReadonlyRootfs: true,
			Tmpfs: map[string]string{
				"/tmp":         "size=512m,mode=1777",
				"/home/chrome": fmt.Sprintf("size=64m,mode=0700,uid=%d", BrowserUID),
			},
			Mounts:    []mount{volume(c.SocketVolume, shim.Root, path.Join("browsers", e.id))},
			LogConfig: logConfig{Type: "json-file", Config: map[string]string{"max-size": "1m", "max-file": "1"}},
		},
	}
	if c.DiskDevice != "" {
		spec.HostConfig.BlkioDeviceWriteBps = []deviceRate{{Path: c.DiskDevice, Rate: c.WriteMBps << 20}}
	}
	if s.Proxy != "" {
		spec.Labels[labelProxied] = "1" // only the fact: the address holds a password
	}
	if s.Profile == "" {
		spec.HostConfig.Tmpfs[shim.DataDir] = fmt.Sprintf("size=1g,mode=0700,uid=%d", BrowserUID)
	} else {
		spec.HostConfig.Mounts = append(spec.HostConfig.Mounts, volume(c.DataVolume, shim.DataDir, path.Join("profiles", s.Profile)))
	}
	return spec
}

func volume(name, target, subpath string) mount {
	return mount{Type: "volume", Source: name, Target: target, VolumeOptions: volumeOptions{Subpath: subpath}}
}

func env(s browsers.Spec) []string {
	var out []string
	if s.TZ != "" {
		out = append(out, "TZ="+s.TZ)
	}
	if s.Lang != "" {
		out = append(out, shim.EnvLang+"="+s.Lang)
	}
	if s.Width != 0 {
		out = append(out, fmt.Sprintf("%s=%d,%d", shim.EnvSize, s.Width, s.Height))
	}
	if s.Mobile {
		out = append(out, shim.EnvMobile+"=1")
	}
	return out
}
