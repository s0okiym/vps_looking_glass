#ifndef VLG_COMMON_BPF_H
#define VLG_COMMON_BPF_H

#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_core_read.h>
#include <bpf/bpf_tracing.h>
#include "protocol.h"

char LICENSE[] SEC("license") = "GPL";

struct {
	__uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
	__uint(max_entries, 1);
	__type(key, __u32);
	__type(value, struct vlg_counters);
} counters SEC(".maps");

static __always_inline void count(__u64 index)
{
	__u32 key = 0;
	struct vlg_counters *c = bpf_map_lookup_elem(&counters, &key);

	if (c && index < VLG_MAX_COUNTERS)
		__sync_fetch_and_add(&c->values[index], 1);
}

static __always_inline void observe_ns(__u64 base, __u64 ns)
{
	const unsigned int us[] = { VLG_LIMITS_US };

#pragma unroll
	for (int i = 0; i < VLG_BUCKETS - 1; i++) {
		if (ns <= us[i] * 1000ULL) {
			count(base + i);
			return;
		}
	}
	count(base + VLG_BUCKETS - 1);
}

#endif
