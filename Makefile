VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/hanhan258/group-ping/internal/version.Version=$(VERSION)
DIST := dist
AGENT_TARGETS := linux/amd64 linux/arm64 linux/arm linux/386 linux/mips linux/mipsle linux/riscv64 darwin/amd64 darwin/arm64 windows/amd64 freebsd/amd64

.PHONY: all server agents clean run

all: server agents

server:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/group-ping-server ./cmd/server

agents:
	@for t in $(AGENT_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=""; [ "$$os" = windows ] && ext=".exe"; \
		echo "build agent $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch GOMIPS=softfloat GOARM=7 go build -trimpath -ldflags "$(LDFLAGS)" \
			-o $(DIST)/group-ping-agent-$$os-$$arch$$ext ./cmd/agent || exit 1; \
	done

run: agents
	go run ./cmd/server

clean:
	rm -rf $(DIST)
