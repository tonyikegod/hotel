//go:build !windows

package main

// listener names the programs that have a TCP port open, where the system
// says (Windows, for setup).
func listener(int) []string { return nil }
