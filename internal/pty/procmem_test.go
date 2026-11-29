package pty

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

func procArgs(argc int, parts ...string) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, uint32(argc))
	return append(b, []byte(strings.Join(parts, "\x00")+"\x00")...)
}

func TestParseProcArgsFindsTheMarkerInTheEnvironment(t *testing.T) {
	// exe, padding, two arguments, then the environment and its end.
	b := procArgs(2, "/usr/local/bin/node\x00\x00\x00", "node", "HADRON_SESSION_ID=fake", "PATH=/bin", "HADRON_SESSION_ID=s-1", "", "junk=after")
	exe, v := parseProcArgs(b, "HADRON_SESSION_ID")
	if exe != "/usr/local/bin/node" {
		t.Fatalf("exe = %q", exe)
	}
	// The second argument looks like the variable but is an argument, not the environment.
	if v != "s-1" {
		t.Fatalf("value = %q, want s-1", v)
	}
	if _, v := parseProcArgs(b, "junk"); v != "" {
		t.Fatalf("read past the end of the environment: %q", v)
	}
	if exe, v := parseProcArgs([]byte{1, 0}, "X"); exe != "" || v != "" {
		t.Fatal("a short buffer must read as nothing")
	}
}

func TestThisProcessReadsItsOwnMemoryAndEnvironment(t *testing.T) {
	if len(Processes()) == 0 {
		t.Skip("the process table is not read on this platform")
	}
	fp, peak, ok := ProcessMemory(os.Getpid())
	if !ok || fp == 0 || peak < fp {
		t.Fatalf("memory = %d, peak %d, ok %v", fp, peak, ok)
	}
	if _, _, ok := ProcessExec(os.Getpid(), "HOME"); !ok {
		t.Fatal("could not read this process's arguments")
	}
	if m := SystemMemory(); m.Total == 0 || m.Available == 0 || m.Available > m.Total {
		t.Fatalf("system memory = %+v", m)
	}
}
