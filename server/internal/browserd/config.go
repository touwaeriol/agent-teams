package browserd

import (
	"fmt"
	"strconv"
	"time"
)

// Config is browserd's environment.
type Config struct {
	Dir          string // the shared socket directory (AGENT_TEAMS_BROWSER_DIR)
	DataDir      string // the profile volume
	DockerSocket string
	Name         string // prefix of the containers, and what tells two services on one machine apart
	Image        string
	SocketVolume string // Docker's names of the volumes mounted at Dir and DataDir
	DataVolume   string

	Max       int
	MemoryMB  int64
	CPUs      float64
	PIDs      int64
	DiskMB    int64         // profile and files of one browser
	MaxFiles  int64         // and how many files that may be
	Heartbeat time.Duration // close everything after this long without a word from the control plane

	// The volumes' file systems must keep this much free, or browsers are closed.
	MinFreeGB        int64
	MinInodesPercent float64

	DiskDevice string // whole disk under the volumes, to limit how fast a browser writes; empty = no limit
	WriteMBps  int64

	Statfs func(path string) (space, error)
	Chown  func(path string, uid, gid int) error // os.Lchown
}

// LoadConfig reads the environment; dir is AGENT_TEAMS_BROWSER_DIR.
func LoadConfig(dir string, getenv func(string) string) (Config, error) {
	str := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	var bad error
	num := func(key, def string) float64 {
		v, err := strconv.ParseFloat(str(key, def), 64)
		if err != nil || !(v > 0 && v < 1e9) {
			bad = fmt.Errorf("%s must be a positive number", key)
		}
		return v
	}
	c := Config{
		Dir:              dir,
		DataDir:          str("BROWSER_DATA_DIR", "/data"),
		DockerSocket:     str("BROWSER_DOCKER_SOCKET", "/var/run/docker.sock"),
		Name:             str("BROWSER_NAME", "agent-teams-browser"),
		Image:            getenv("BROWSER_IMAGE"),
		SocketVolume:     str("BROWSER_SOCKET_VOLUME", "agent-teams-browser-sock"),
		DataVolume:       str("BROWSER_DATA_VOLUME", "agent-teams-browser-data"),
		Max:              int(num("BROWSER_MAX", "8")),
		MemoryMB:         int64(num("BROWSER_MEMORY_MB", "2048")),
		CPUs:             num("BROWSER_CPUS", "1"),
		PIDs:             int64(num("BROWSER_PIDS", "512")),
		DiskMB:           int64(num("BROWSER_DISK_MB", "5120")),
		MaxFiles:         int64(num("BROWSER_MAX_FILES", "200000")),
		MinFreeGB:        int64(num("BROWSER_MIN_FREE_GB", "20")),
		DiskDevice:       getenv("BROWSER_DISK_DEVICE"),
		WriteMBps:        int64(num("BROWSER_DISK_WRITE_MBPS", "50")),
		MinInodesPercent: num("BROWSER_MIN_FREE_INODES_PERCENT", "5"),
		Heartbeat:        time.Duration(num("BROWSER_HEARTBEAT_MINUTES", "30") * float64(time.Minute)),
	}
	if bad == nil && c.Image == "" {
		bad = fmt.Errorf("BROWSER_IMAGE is required")
	}
	return c, bad
}
