//go:build !darwin

package pty

// Processes is not read on this platform.
func Processes() []Proc { return nil }

// ProcessMemory is not read on this platform.
func ProcessMemory(pid int) (footprint, peak uint64, ok bool) { return 0, 0, false }

// ProcessExec is not read on this platform.
func ProcessExec(pid int, envKey string) (exe, value string, ok bool) { return "", "", false }

// SystemMemory is not read on this platform.
func SystemMemory() Memory { return Memory{} }
