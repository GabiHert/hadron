//go:build darwin

package pty

/*
#include <libproc.h>
#include <sys/resource.h>
#include <mach/mach.h>
#include <mach/mach_host.h>

// hadron_proc_mem reads a process's physical footprint (what Activity Monitor calls Memory) and its
// lifetime peak, in bytes. It returns -1 when the process is gone or belongs to another user.
static int hadron_proc_mem(int pid, unsigned long long *footprint, unsigned long long *peak) {
	struct rusage_info_v4 ri;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V4, (rusage_info_t *)&ri) != 0) return -1;
	*footprint = ri.ri_phys_footprint;
	*peak = ri.ri_lifetime_max_phys_footprint;
	return 0;
}

// hadron_vm reads the system's page counts: free, inactive, speculative, purgeable, wired and
// compressor pages, and the page size.
static int hadron_vm(unsigned long long out[7]) {
	vm_statistics64_data_t vs;
	mach_msg_type_number_t n = HOST_VM_INFO64_COUNT;
	mach_port_t host = mach_host_self();
	kern_return_t kr = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vs, &n);
	mach_port_deallocate(mach_task_self(), host);
	if (kr != KERN_SUCCESS) return -1;
	vm_size_t page = 0;
	host_page_size(mach_host_self(), &page);
	out[0] = vs.free_count; out[1] = vs.inactive_count; out[2] = vs.speculative_count;
	out[3] = vs.purgeable_count; out[4] = vs.wire_count; out[5] = vs.compressor_page_count;
	out[6] = page;
	return 0;
}
*/
import "C"

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// Processes lists every process on the Mac with its parent, owner and start time. It reads the
// kernel's process table once.
func Processes() []Proc {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	out := make([]Proc, 0, len(all))
	for _, p := range all {
		st := p.Proc.P_starttime
		out = append(out, Proc{
			PID:   int(p.Proc.P_pid),
			PPID:  int(p.Eproc.Ppid),
			UID:   p.Eproc.Ucred.Uid,
			Start: st.Sec*1_000_000 + int64(st.Usec),
			Comm:  commName(p.Proc.P_comm[:]),
		})
	}
	return out
}

// ProcessMemory is a process's physical footprint and lifetime peak footprint, in bytes; ok is
// false when it cannot be read (the process is gone or belongs to another user).
func ProcessMemory(pid int) (footprint, peak uint64, ok bool) {
	var fp, pk C.ulonglong
	if pid <= 0 || C.hadron_proc_mem(C.int(pid), &fp, &pk) != 0 {
		return 0, 0, false
	}
	return uint64(fp), uint64(pk), true
}

// ProcessExec is a process's executable path and the value of one variable of the environment it
// started with ("" when it is not set). ok is false when they cannot be read: the process is gone,
// belongs to another user, or hides its arguments.
func ProcessExec(pid int, envKey string) (exe, value string, ok bool) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return "", "", false
	}
	exe, value = parseProcArgs(b, envKey)
	return exe, value, true
}

// SystemMemory reads the Mac's memory: its RAM, what is free or can be freed at once, wired and
// compressed memory, and swap.
func SystemMemory() Memory {
	var m Memory
	if v, err := unix.SysctlUint64("hw.memsize"); err == nil {
		m.Total = v
	}
	var c [7]C.ulonglong
	if C.hadron_vm(&c[0]) == 0 {
		page := uint64(c[6])
		m.Available = (uint64(c[0]) + uint64(c[1]) + uint64(c[2]) + uint64(c[3])) * page
		m.Wired = uint64(c[4]) * page
		m.Compressed = uint64(c[5]) * page
	}
	// struct xsw_usage { u_int64 total, avail, used; u_int32 pagesize; boolean_t encrypted; }
	if b, err := unix.SysctlRaw("vm.swapusage"); err == nil && len(b) >= 24 {
		m.SwapTotal = binary.LittleEndian.Uint64(b[0:8])
		m.SwapUsed = binary.LittleEndian.Uint64(b[16:24])
	}
	m.Pressure = MemoryPressure()
	return m
}
