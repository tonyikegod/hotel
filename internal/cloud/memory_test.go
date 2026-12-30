package cloud

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMemoryForFollowsTheLimit: under Docker or a systemd MemoryMax the
// machine's /proc/meminfo shows the whole host, and the VPS sized how many
// hotels it keeps open from that (T177).
func TestMemoryForFollowsTheLimit(t *testing.T) {
	put := func(root, name, body string) {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	host := "MemTotal:       16384000 kB\n" // about 16 GB
	cases := []struct {
		name  string
		files map[string]string
		want  int64
	}{
		{"machine only", map[string]string{"proc/meminfo": host}, 16384000 << 10},
		{"container, cgroup v2", map[string]string{"proc/meminfo": host, "sys/fs/cgroup/memory.max": "2147483648\n"}, 2 << 30},
		{"systemd MemoryMax", map[string]string{"proc/meminfo": host, "proc/self/cgroup": "0::/system.slice/hms.service\n", "sys/fs/cgroup/system.slice/hms.service/memory.max": "1610612736\n"}, 1536 << 20},
		{"no limit set", map[string]string{"proc/meminfo": host, "proc/self/cgroup": "0::/system.slice/hms.service\n", "sys/fs/cgroup/system.slice/hms.service/memory.max": "max\n"}, 16384000 << 10},
		{"cgroup v1", map[string]string{"proc/meminfo": host, "sys/fs/cgroup/memory/memory.limit_in_bytes": "1073741824\n"}, 1 << 30},
		{"v1 unlimited", map[string]string{"proc/meminfo": host, "sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n"}, 16384000 << 10},
		{"the slice above the service has the limit", map[string]string{"proc/meminfo": host, "proc/self/cgroup": "0::/hotel.slice/hms.service\n",
			"sys/fs/cgroup/hotel.slice/hms.service/memory.max": "max\n", "sys/fs/cgroup/hotel.slice/memory.max": "1073741824\n"}, 1 << 30},
		{"the smallest of several wins", map[string]string{"proc/meminfo": host, "proc/self/cgroup": "0::/a/b/c\n",
			"sys/fs/cgroup/a/b/c/memory.max": "3221225472\n", "sys/fs/cgroup/a/b/memory.max": "2147483648\n", "sys/fs/cgroup/a/memory.max": "4294967296\n"}, 2 << 30},
		{"v1, this program's own group", map[string]string{"proc/meminfo": host, "proc/self/cgroup": "5:cpu,cpuacct:/x\n4:memory:/docker/abc\n",
			"sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes": "536870912\n"}, 512 << 20},
		{"a limit above the machine", map[string]string{"proc/meminfo": host, "sys/fs/cgroup/memory.max": "99999999999999\n"}, 16384000 << 10},
		{"nonsense is no limit", map[string]string{"proc/meminfo": host, "proc/self/cgroup": "0::/../../etc\nrubbish\n0::relative\n",
			"sys/fs/cgroup/memory.max": "-5\n", "sys/fs/cgroup/memory/memory.limit_in_bytes": "99999999999999999999999\n"}, 16384000 << 10},
		{"nothing to read, as on Windows", map[string]string{"empty": ""}, 0},
	}
	for _, c := range cases {
		root := t.TempDir()
		for n, b := range c.files {
			put(root, n, b)
		}
		if got := memoryFor(root); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	if n := openHotelsFor(2 << 30); n != 1024 {
		t.Errorf("2 GB keeps %d open", n)
	}
	if n := openHotelsFor(0); n != 400 {
		t.Errorf("unknown memory keeps %d open", n)
	}
	for typed, want := range map[int]int{-3: 0, 0: 0, 1: minOpenHotels, 500: 500, 99_000_000: maxOpenHotels} {
		if n := typedOpenHotels(typed); n != want {
			t.Errorf("HMS_OPEN_HOTELS=%d keeps %d, want %d", typed, n, want)
		}
	}
}
