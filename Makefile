BINARY := bin/uptime-monitor
MODULE := github.com/Justity/uptime-monitor
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/version.Version=$(VERSION) \
	-X $(MODULE)/internal/version.Commit=$(COMMIT) \
	-X $(MODULE)/internal/version.Date=$(DATE)

.PHONY: all build test race lint fmt run docker compose-up clean

all: build

build:
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/uptime-monitor

test:
	go test ./...

race:
	go test -race -count=1 ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -w .

run:
	go run ./cmd/uptime-monitor

docker:
	docker build -t uptime-monitor:$(VERSION) .

compose-up:
	docker compose up -d --build

clean:
	rm -rf bin/ coverage.out
