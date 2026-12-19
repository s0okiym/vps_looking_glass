#include "common.bpf.h"
#include <bpf/bpf_endian.h>

const volatile __u16 tunnel_port;

/* The CLOSE path can reset skc_num before firing inet_sock_set_state.
 * inet_sport still identifies the original local port. A connection to
 * a local model has one server endpoint in its model lane and one client
 * endpoint in "other". Never infer ownership from the interrupting task. */
static __always_inline int record(const struct sock *sk, enum vlg_event ev)
{
	__u16 port = sk->__sk_common.skc_num;
	if (!port && ev == VLG_CLOSED)
		port = bpf_ntohs(BPF_CORE_READ((const struct inet_sock *)sk, inet_sport));
	enum vlg_lane lane;

	switch (port) {
#define AS_CASE(upper, lower, n) case n: lane = upper; break;
	VLG_PORTS(AS_CASE)
#undef AS_CASE
	default:
		lane = port && port == tunnel_port ? VLG_TUNNEL : VLG_OTHER;
	}
	count(lane * VLG_EVENT_COUNT + ev);
	return 0;
}

SEC("tp_btf/tcp_retransmit_skb")
int BPF_PROG(vlg_retrans, const struct sock *sk)
{
	return record(sk, VLG_RETRANS);
}

SEC("tp_btf/tcp_retransmit_synack")
int BPF_PROG(vlg_synack, const struct sock *sk)
{
	return record(sk, VLG_SYNACK);
}

SEC("tp_btf/inet_sock_set_state")
int BPF_PROG(vlg_state, const struct sock *sk, int old_state, int new_state)
{
	if (sk->sk_protocol != IPPROTO_TCP)
		return 0;
	if (new_state == TCP_ESTABLISHED)
		return record(sk, VLG_ESTABLISHED);
	if (new_state == TCP_CLOSE && old_state != TCP_LISTEN)
		return record(sk, VLG_CLOSED);
	return 0;
}
