//go:build !linux && !darwin && !windows

package disk

// Free is the space left for new files where dir is, if the system says.
func Free(string) (uint64, bool) { return 0, false }
