BINARY  := telesift
PKG     := github.com/Coder-s-OG-s/telesift
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(PKG)/internal/version.Version=$(VERSION) \
	-X $(PKG)/internal/version.Commit=$(COMMIT) \
	-X $(PKG)/internal/version.Date=$(DATE)

.PHONY: all build test cover fmt vet lint tidy vulncheck check clean demo demo-scan demo-down release-snapshot

all: check build

## build: compile the telesift binary into bin/
build:
	go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/telesift

## test: run all tests with the race detector
test:
	go test -race ./...

## cover: run tests and open the coverage report
cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out

## fmt: format all Go code
fmt:
	gofmt -w .

## vet: run go vet
vet:
	go vet ./...

## lint: run golangci-lint (install: https://golangci-lint.run/welcome/install/)
lint:
	golangci-lint run

## vulncheck: report known vulnerabilities (install: go install golang.org/x/vuln/cmd/govulncheck@v1.7.0, needs jq)
vulncheck:
	bash hack/govulncheck.sh

## tidy: tidy go.mod and go.sum
tidy:
	go mod tidy

## check: everything CI runs, except the DCO check
check: vet lint test
	@test -z "$$(gofmt -l .)" || (echo "Run 'make fmt'"; gofmt -l .; exit 1)

## demo: create the local demo cluster (kind + kube-prometheus-stack), see demo/README.md
demo:
	bash demo/up.sh

## demo-scan: scan the demo cluster and write demo/out/
demo-scan: build
	bash demo/scan.sh

## demo-down: delete the demo cluster
demo-down:
	bash demo/down.sh

## release-snapshot: build every release target into dist/ without publishing
release-snapshot:
	goreleaser release --snapshot --clean

## clean: remove build output
clean:
	rm -rf bin dist coverage.out

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //'
