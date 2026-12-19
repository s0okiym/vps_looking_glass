#include "common.bpf.h"
#include <linux/errno.h>

const volatile __u64 target_id;
const volatile __u32 target_level;

struct wait_start {
	__u64 since;
	__u32 histogram;
};

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 4096);
	__type(key, __u32); /* TID, shared across CPUs for migrating tasks */
	__type(value, struct wait_start);
} waits SEC(".maps");

/* Test membership on the actual task at the time of each event. No race
 * with userspace scans of cgroup.threads, and new threads are included.
 * cgroup v2's kernfs ID is the cgroup directory inode on this 64-bit host. */
static __always_inline bool in_target(struct task_struct *task)
{
	struct cgroup *cg = task->cgroups->dfl_cgrp;
	__u32 level = target_level;

	if (!task->pid || cg->level < (int)level)
		return false;
	if (cg->level == level)
		return cg->kn->id == target_id;

	/* ancestors[] is a variable-sized array. Copy the pointer at the
	 * selected depth only after establishing that it exists. */
	struct cgroup *ancestor = NULL;
	struct cgroup **base = &cg->ancestors[0];
	if (bpf_probe_read_kernel(&ancestor, sizeof(ancestor), base + level))
		return false;
	return BPF_CORE_READ(ancestor, kn, id) == target_id;
}

static __always_inline void start(struct task_struct *t, __u32 histogram)
{
	if (!in_target(t))
		return;
	__u32 tid = t->pid;
	struct wait_start entry = {
		.since = bpf_ktime_get_ns(),
		.histogram = histogram,
	};

	long result = bpf_map_update_elem(&waits, &tid, &entry, BPF_NOEXIST);
	if (result == -EEXIST) {
		/* Two enqueue signals can race for a task already runnable.
		 * Keep the first enqueue and report the unmatched event. */
		count(VLG_MISSES);
	} else if (result) {
		count(VLG_ERRORS);
	}
}

SEC("tp_btf/sched_wakeup")
int BPF_PROG(vlg_wakeup, struct task_struct *t)
{
	start(t, VLG_FIRST);
	return 0;
}

SEC("tp_btf/sched_wakeup_new")
int BPF_PROG(vlg_new_task, struct task_struct *t)
{
	start(t, VLG_FIRST);
	return 0;
}

SEC("tp_btf/sched_switch")
int BPF_PROG(vlg_switch, bool preempt, struct task_struct *prev,
	     struct task_struct *next, unsigned int prev_state)
{
	/* A runnable switch-out includes preemption and voluntary yield.
	 * Sleeping threads instead get a timestamp at the next wakeup. */
	if (preempt || prev_state == 0)
		start(prev, VLG_SECOND);

	__u32 tid = next->pid;
	struct wait_start *pending = bpf_map_lookup_elem(&waits, &tid);

	if (pending) {
		__u64 elapsed = bpf_ktime_get_ns() - pending->since;
		__u32 base = pending->histogram;
		bpf_map_delete_elem(&waits, &tid);
		if (in_target(next))
			observe_ns(base, elapsed);
		else
			count(VLG_MISSES); /* moved out of the selected group */
	} else if (in_target(next)) {
		count(VLG_MISSES); /* e.g. runnable before probes attached */
	}
	return 0;
}

SEC("tp_btf/sched_process_exit")
int BPF_PROG(vlg_task_exit, struct task_struct *t)
{
	__u32 tid = t->pid;
	bpf_map_delete_elem(&waits, &tid);
	return 0;
}
