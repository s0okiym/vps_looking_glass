#include "common.bpf.h"

/* In-flight requests are correlated by their ephemeral kernel identity,
 * never by sector or by the thread completing the request. */
struct dispatch {
	__u64 ns;
	__u64 start_time;
	__u32 histogram;
	bool failed;
};

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 8192);
	__type(key, __u64);
	__type(value, struct dispatch);
} inflight SEC(".maps");

/* Linux block/blk_types.h defines REQ_OP_BITS as 8. Only account for
 * payload reads and writes, not flushes, discards or passthrough. */
static __always_inline bool payload(unsigned int op)
{
	return op == REQ_OP_READ || op == REQ_OP_WRITE;
}

SEC("tp_btf/block_rq_issue")
int BPF_PROG(vlg_issue, struct request *rq)
{
	unsigned int op = rq->cmd_flags & 0xff;
	if (!payload(op) || !rq->__data_len)
		return 0;
	__u64 key = (__u64)rq;
	struct dispatch d = {
		.ns = bpf_ktime_get_ns(),
		.start_time = rq->start_time_ns,
		.histogram = op == REQ_OP_READ ? VLG_FIRST : VLG_SECOND,
	};

	if (bpf_map_update_elem(&inflight, &key, &d, BPF_NOEXIST)) {
		count(VLG_ERRORS);
		bpf_map_update_elem(&inflight, &key, &d, BPF_EXIST);
	}
	return 0;
}

SEC("tp_btf/block_rq_requeue")
int BPF_PROG(vlg_requeue, struct request *rq)
{
	/* Discard the abandoned dispatch. A retry will get a fresh timestamp. */
	__u64 key = (__u64)rq;
	if (!bpf_map_delete_elem(&inflight, &key))
		count(VLG_REQUEUES);
	return 0;
}

SEC("tp_btf/block_rq_complete")
int BPF_PROG(vlg_complete, struct request *rq, blk_status_t status,
	     unsigned int bytes)
{
	__u64 key = (__u64)rq;
	struct dispatch *d = bpf_map_lookup_elem(&inflight, &key);
	if (!d) {
		if (payload(rq->cmd_flags & 0xff) && rq->__data_len)
			count(VLG_MISSES);
		return 0;
	}
	if (rq->start_time_ns != d->start_time) {
		bpf_map_delete_elem(&inflight, &key);
		count(VLG_MISSES);
		return 0;
	}
	if (status && !d->failed) {
		d->failed = true;
		count(VLG_ERRORS);
	}
	/* blk_update_request emits this event before subtracting bytes.
	 * One request can complete in parts. Only the last part is timed. */
	if (bytes < rq->__data_len)
		return 0;
	if (!d->failed && bytes == rq->__data_len && bytes)
		observe_ns(d->histogram, bpf_ktime_get_ns() - d->ns);
	else if (!d->failed)
		count(VLG_MISSES);
	bpf_map_delete_elem(&inflight, &key);
	return 0;
}
