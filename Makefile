GO ?= go
GOFLAGS := -tags libsqlite3 -trimpath
.PHONY: all build test race check smoke install clean
all: build
build:
	$(MAKE) -C bpf
	mkdir -p bin
	$(GO) build $(GOFLAGS) -o bin/vlg ./cmd/vlg
test:
	$(GO) test $(GOFLAGS) ./...
	$(MAKE) -C bpf check
	node --test web/test/*.mjs
race:
	$(GO) test -tags libsqlite3 -race ./...
check:
	$(GO) vet $(GOFLAGS) ./...
	$(GO) mod verify
smoke:
	$(MAKE) -C bpf smoke
install: build
	./deploy/install.sh
clean:
	$(MAKE) -C bpf clean
	rm -f bin/vlg
