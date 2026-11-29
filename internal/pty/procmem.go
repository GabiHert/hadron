package pty

import (
	"encoding/binary"
	"strings"
)

// parseProcArgs reads kern.procargs2: argc, the executable path, NUL padding, then argc arguments
// and the environment as KEY=VALUE strings, each ended by one NUL, up to an empty string.
func parseProcArgs(b []byte, envKey string) (exe, value string) {
	if len(b) < 4 {
		return "", ""
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	rest := string(b[4:])
	i := strings.IndexByte(rest, 0)
	if i < 0 {
		return rest, ""
	}
	exe, rest = rest[:i], strings.TrimLeft(rest[i:], "\x00")
	parts := strings.Split(rest, "\x00")
	if argc > len(parts) {
		return exe, ""
	}
	prefix := envKey + "="
	for _, kv := range parts[argc:] {
		if kv == "" {
			break
		}
		if strings.HasPrefix(kv, prefix) {
			return exe, kv[len(prefix):]
		}
	}
	return exe, ""
}

// Proc is one row of the process table.
type Proc struct {
	PID, PPID int
	UID       uint32
	// Start is when the process started, in microseconds since 1970. With the pid it names a
	// process for good: a pid the system reuses gets a new start time.
	Start int64
	// Comm is the short command name the kernel keeps (16 characters at most).
	Comm string
}

// Memory is the Mac's memory as a whole, in bytes.
type Memory struct {
	Total uint64
	// Available is free memory plus what macOS can take back at once (inactive, speculative and
	// purgeable pages).
	Available  uint64
	Wired      uint64
	Compressed uint64
	SwapTotal  uint64
	SwapUsed   uint64
	// Pressure is the level macOS reports: PressureNormal, PressureWarning or PressureCritical.
	Pressure int
}
