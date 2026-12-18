//go:build linux || darwin

package disk

import "syscall"

// Free is the space left for new files where dir is, if the system says.
func Free(dir string) (uint64, bool) {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return 0, false
	}
	return uint64(s.Bavail) * uint64(s.Bsize), true
}
