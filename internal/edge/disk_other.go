//go:build !linux && !darwin && !windows

package edge

func diskSpace(string) (uint64, bool) { return 0, false }
