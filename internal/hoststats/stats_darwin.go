//go:build cgo

package hoststats

/*
#include <mach/mach.h>
#include <stdint.h>
#include <sys/sysctl.h>

static int read_host_stats(uint64_t *busy, uint64_t *idle, uint64_t *used, uint64_t *total) {
	size_t size = sizeof(*total);
	if (sysctlbyname("hw.memsize", total, &size, NULL, 0) != 0) {
		return 0;
	}
	mach_port_t host = mach_host_self();
	host_cpu_load_info_data_t cpu;
	mach_msg_type_number_t count = HOST_CPU_LOAD_INFO_COUNT;
	kern_return_t cpu_result = host_statistics(host, HOST_CPU_LOAD_INFO, (host_info_t)&cpu, &count);
	vm_statistics64_data_t vm;
	count = HOST_VM_INFO64_COUNT;
	kern_return_t vm_result = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vm, &count);
	vm_size_t page_size;
	kern_return_t page_result = host_page_size(host, &page_size);
	mach_port_deallocate(mach_task_self(), host);
	if (cpu_result != KERN_SUCCESS || vm_result != KERN_SUCCESS || page_result != KERN_SUCCESS) {
		return 0;
	}
	*busy = (uint64_t)cpu.cpu_ticks[CPU_STATE_USER] + cpu.cpu_ticks[CPU_STATE_SYSTEM] + cpu.cpu_ticks[CPU_STATE_NICE];
	*idle = cpu.cpu_ticks[CPU_STATE_IDLE];
	// Include anonymous, wired and compressed physical pages and exclude reclaimable pages.
	uint64_t pages = (uint64_t)vm.internal_page_count + vm.wire_count + vm.compressor_page_count;
	*used = (pages > vm.purgeable_count ? pages - vm.purgeable_count : 0) * page_size;
	return 1;
}
*/
import "C"
import "errors"

func readCounters() (counters, error) {
	var busy, idle, used, total C.uint64_t
	if C.read_host_stats(&busy, &idle, &used, &total) == 0 {
		return counters{}, errors.New("cannot read macOS host counters")
	}
	return counters{busy: uint64(busy), idle: uint64(idle), memoryUsed: uint64(used), memoryTotal: uint64(total)}, nil
}
