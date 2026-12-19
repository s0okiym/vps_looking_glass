#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <linux/magic.h>
#include <signal.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/vfs.h>
#include <time.h>
#include <unistd.h>

#include <bpf/bpf.h>
#include <bpf/libbpf.h>
#include "protocol.h"
#include "block.skel.h"
#include "net.skel.h"
#include "sched.skel.h"

#define DEEP_SECONDS 60
#define CGROUP_ROOT "/sys/fs/cgroup"

enum mode { NET, SCHED, BLOCK };
struct config {
	enum mode mode;
	unsigned short tunnel_port;
	char group[PATH_MAX];
	ino_t group_id;
	unsigned int group_level;
};

static const char *lanes[] = {
#define AS_NAME(upper, lower, port) [upper] = #lower,
	VLG_PORTS(AS_NAME)
#undef AS_NAME
	[VLG_TUNNEL] = "tunnel",
	[VLG_OTHER] = "other"
};
static const char *events[] = {
	[VLG_RETRANS] = "retrans", [VLG_SYNACK] = "synack",
	[VLG_ESTABLISHED] = "established", [VLG_CLOSED] = "closed",
};

/* Full verifier dumps may contain kernel addresses. In production emit
 * only the first line of a libbpf warning, never instructions or traces. */
static int warning(enum libbpf_print_level level, const char *fmt, va_list args)
{
	char line[256];

	if (level != LIBBPF_WARN)
		return 0;
	vsnprintf(line, sizeof(line), fmt, args);
	line[strcspn(line, "\n")] = '\0';
	return fprintf(stderr, "%s\n", line);
}

static volatile sig_atomic_t stopping;

static void stop(int sig)
{
	(void)sig;
	stopping = 1;
}

static bool group_config(const char *arg, struct config *cfg)
{
	struct stat info;
	struct statfs fs;

	if (!realpath(arg, cfg->group) ||
	    strncmp(cfg->group, CGROUP_ROOT "/", sizeof(CGROUP_ROOT)) ||
	    statfs(cfg->group, &fs) || fs.f_type != CGROUP2_SUPER_MAGIC ||
	    stat(cfg->group, &info) || !S_ISDIR(info.st_mode))
		return false;

	/* The root cgroup has level zero. Fail closed if its visible
	 * ancestors don't match the host hierarchy (e.g. a container). */
	cfg->mode = SCHED;
	cfg->group_id = info.st_ino;
	for (char *p = cfg->group + strlen(CGROUP_ROOT); *p; p++)
		if (*p == '/')
			cfg->group_level++;
	return true;
}

static bool parse(int argc, char **argv, struct config *cfg)
{
	if (argc == 2 && !strcmp(argv[1], "block")) {
		cfg->mode = BLOCK;
		return true;
	}
	if (argc == 3 && !strcmp(argv[1], "sched"))
		return group_config(argv[2], cfg);
	if (argc < 2 || strcmp(argv[1], "net"))
		return false;
	cfg->mode = NET;
	if (argc == 2)
		return true;
	if (argc != 4 || strcmp(argv[2], "--tunnel-port") ||
	    strspn(argv[3], "0123456789") != strlen(argv[3]))
		return false;
	long port = strtol(argv[3], NULL, 10);
	if (port < 1 || port > 65535)
		return false;
	cfg->tunnel_port = port;
	return true;
}

static int emit(enum mode mode, const struct vlg_counters *delta)
{
	const unsigned long long *v = delta->values;

	putchar('{');
	if (mode == NET) {
		for (int lane = 0; lane < VLG_LANE_COUNT; lane++) {
			for (int ev = 0; ev < VLG_EVENT_COUNT; ev++) {
				int i = lane * VLG_EVENT_COUNT + ev;
				printf("%s\"%s.%s\":%llu", i ? "," : "",
				       lanes[lane], events[ev], v[i]);
			}
		}
	} else {
		const char *first = mode == SCHED ? "wake" : "read";
		const char *second = mode == SCHED ? "preempt" : "write";

		for (int base = 0; base < VLG_BUCKETS * 2; base += VLG_BUCKETS) {
			printf("\"%s\":[", base ? second : first);
			for (int i = 0; i < VLG_BUCKETS; i++)
				printf("%s%llu", i ? "," : "", v[base + i]);
			printf("],");
		}
		printf("\"misses\":%llu,\"errors\":%llu", v[VLG_MISSES], v[VLG_ERRORS]);
		if (mode == BLOCK)
			printf(",\"requeues\":%llu", v[VLG_REQUEUES]);
	}
	puts("}");
	return fflush(stdout) || ferror(stdout);
}

/* Cumulative per-CPU values never need clearing. Subtract the previous
 * snapshot to avoid losing updates racing with a read-then-clear. */
static int sample(int fd, const struct config *cfg)
{
	int ncpu = libbpf_num_possible_cpus();
	struct vlg_counters *values;
	struct vlg_counters last = {0};
	struct timespec deadline, now;
	unsigned int key = 0;
	int result = 1;

	if (ncpu <= 0 || !(values = calloc(ncpu, sizeof(*values)))) {
		fprintf(stderr, "Cannot allocate per-CPU snapshot\n");
		return 1;
	}

	clock_gettime(CLOCK_MONOTONIC, &deadline);
	time_t end = deadline.tv_sec + DEEP_SECONDS;
	while (!stopping) {
		struct vlg_counters total = {0}, delta = {0};
		deadline.tv_sec++;
		int err = clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &deadline, NULL);
		if (stopping)
			break;
		if (err) {
			fprintf(stderr, "clock_nanosleep: %s\n", strerror(err));
			goto done;
		}
		if (cfg->mode == SCHED) {
			struct stat st;
			if (stat(cfg->group, &st) || st.st_ino != cfg->group_id) {
				fprintf(stderr, "Target cgroup disappeared or was recreated\n");
				goto done;
			}
		}
		if (bpf_map_lookup_elem(fd, &key, values)) {
			perror("Reading BPF counters");
			goto done;
		}
		for (int i = 0; i < VLG_MAX_COUNTERS; i++) {
			for (int cpu = 0; cpu < ncpu; cpu++)
				total.values[i] += values[cpu].values[i];
			delta.values[i] = total.values[i] - last.values[i];
		}
		last = total;
		if (emit(cfg->mode, &delta)) {
			fprintf(stderr, "Cannot deliver complete snapshot\n");
			goto done;
		}
		clock_gettime(CLOCK_MONOTONIC, &now);
		if (cfg->mode != NET && deadline.tv_sec >= end)
			break;
		/* If descheduled for a full interval, do not backfill zeros. */
		if (now.tv_sec > deadline.tv_sec + 1 ||
		    (now.tv_sec == deadline.tv_sec + 1 && now.tv_nsec >= deadline.tv_nsec))
			deadline = now;
	}
	result = 0;
done:
	free(values);
	return result;
}

int main(int argc, char **argv)
{
	struct config cfg = {0};
	struct net_bpf *net = NULL;
	struct sched_bpf *sched = NULL;
	struct block_bpf *block = NULL;
	struct bpf_map *counters = NULL;
	int result = 1;

	if (!parse(argc, argv, &cfg)) {
		fprintf(stderr, "usage: vlg-probe net [--tunnel-port N] | sched /sys/fs/cgroup/GROUP | block\n");
		return 2;
	}
	libbpf_set_print(warning);
	signal(SIGINT, stop);
	signal(SIGTERM, stop);

	switch (cfg.mode) {
	case NET:
		net = net_bpf__open();
		if (!net)
			goto done;
		net->rodata->tunnel_port = cfg.tunnel_port;
		if (net_bpf__load(net) || net_bpf__attach(net))
			goto done;
		counters = net->maps.counters;
		break;
	case SCHED:
		sched = sched_bpf__open();
		if (!sched)
			goto done;
		sched->rodata->target_id = cfg.group_id;
		sched->rodata->target_level = cfg.group_level;
		if (sched_bpf__load(sched) || sched_bpf__attach(sched))
			goto done;
		counters = sched->maps.counters;
		break;
	case BLOCK:
		block = block_bpf__open_and_load();
		if (!block || block_bpf__attach(block))
			goto done;
		counters = block->maps.counters;
		break;
	}
	/* Bound lifetime even if the parent stops reading its pipe. */
	if (cfg.mode != NET)
		alarm(DEEP_SECONDS + 1);
	result = sample(bpf_map__fd(counters), &cfg);
done:
	net_bpf__destroy(net);
	sched_bpf__destroy(sched);
	block_bpf__destroy(block);
	return result;
}
