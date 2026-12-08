VERSION := $(shell git describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
PREFIX ?= $(HOME)/.local

.PHONY: build install test test-int

build: ## the spoka binary in this folder
	go build -ldflags "-X main.version=$(VERSION)" -o spoka ./cmd/spoka

install: ## the spoka binary in $(PREFIX)/bin
	go build -ldflags "-X main.version=$(VERSION)" -o $(PREFIX)/bin/spoka ./cmd/spoka

test: ## fast tests, no PipeWire needed
	go vet ./... && go test -race -count=1 -timeout 120s ./...

test-int: ## against the real PipeWire of this machine (stop Spoka first: spoka stop)
	go test -timeout=10m -tags integration -p 1 -count=1 ./...
