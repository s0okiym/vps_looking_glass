#ifndef VLG_PROTOCOL_H
#define VLG_PROTOCOL_H

/* Counters are per CPU and never reset by the reader. A read of key zero
 * takes a single snapshot of all counters; user space computes deltas. */
#define VLG_PORTS(X)   \
	X(VLG_EDGE, edge, 443) \
	X(VLG_STREAM, stream, 8443) \
	X(VLG_WEB, web, 8444) \
	X(VLG_STUDIO, studio, 18086) \
	X(VLG_TTS, tts, 28100) \
	X(VLG_DESIGN, design, 28101) \
	X(VLG_SFX, sfx, 28102) \
	X(VLG_LLM, llm, 28103)

enum vlg_lane {
#define AS_ENUM(upper, lower, port) upper,
	VLG_PORTS(AS_ENUM)
#undef AS_ENUM
	VLG_TUNNEL,
	VLG_OTHER,
	VLG_LANE_COUNT,
};

enum vlg_event { VLG_RETRANS, VLG_SYNACK, VLG_ESTABLISHED, VLG_CLOSED, VLG_EVENT_COUNT };

/* Each latency bucket has an inclusive upper limit. The final bucket
 * (not listed below) collects everything above 1 second. */
#define VLG_LIMITS_US 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, \
	25000, 50000, 100000, 250000, 500000, 1000000
enum {
	VLG_BUCKETS = 1 + sizeof((unsigned int[]){VLG_LIMITS_US}) / sizeof(unsigned int),
	VLG_FIRST = 0,
	VLG_SECOND = VLG_BUCKETS,
	VLG_MISSES = VLG_BUCKETS * 2,
	VLG_ERRORS,
	VLG_REQUEUES,
	VLG_DEEP_COUNT,
	VLG_NET_COUNT = VLG_LANE_COUNT * VLG_EVENT_COUNT,
	VLG_MAX_COUNTERS = VLG_NET_COUNT > VLG_DEEP_COUNT ? VLG_NET_COUNT : VLG_DEEP_COUNT,
};

struct vlg_counters {
	unsigned long long values[VLG_MAX_COUNTERS];
};

#endif
