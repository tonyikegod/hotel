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
}
