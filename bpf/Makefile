# The loader embeds its BPF object files. No runtime compiler, headers, or
# bpffs mount are needed on the target. Build on a BTF-enabled host.
CLANG ?= clang
CC ?= cc
BPFTOOL ?= bpftool
BTF ?= /sys/kernel/btf/vmlinux
CFLAGS ?= -O2 -g
BPF_ARCH_INCLUDE ?= /usr/include/$(shell $(CC) -dumpmachine)
CPPFLAGS += -Ibuild $(shell pkg-config --cflags libbpf)
LDLIBS += $(shell pkg-config --libs libbpf)
PROBES := net sched block
SKELS := $(PROBES:%=build/%.skel.h)

.PHONY: all clean check smoke
.DELETE_ON_ERROR:
all: build/vlg-probe

build:
	mkdir -p $@

build/vmlinux.h: $(BTF) | build
	$(BPFTOOL) btf dump file $< format c > $@

build/%.bpf.o: %.bpf.c common.bpf.h protocol.h build/vmlinux.h
	$(CLANG) $(CPPFLAGS) -isystem $(BPF_ARCH_INCLUDE) -O2 -g -target bpf -Wall -Werror -c $< -o $@

build/%.skel.h: build/%.bpf.o
	$(BPFTOOL) gen skeleton $< > $@

build/vlg-probe: probe.c protocol.h $(SKELS)
	$(CC) $(CPPFLAGS) $(CFLAGS) -std=gnu11 -Wall -Wextra -Werror -o $@ $< $(LDLIBS)

check: build/vlg-probe
	python3 test.py

# This target actually attaches short-lived probes. Never run implicitly.
smoke: build/vlg-probe
	python3 test.py --live

clean:
	rm -rf build
