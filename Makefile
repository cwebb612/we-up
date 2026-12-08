# We Up build tasks. Run `make help` for the list.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
GOBUILD := CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)'

.DEFAULT_GOAL := build
.PHONY: help build build-go build-amd64 build-arm64 ui test check fmt docker clean

help: ## Show this list
	@grep -E '^[a-z0-9-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-12s %s\n", $$1, $$2}'

build: ui ## Build the UI, then bin/we-up for this machine
	$(MAKE) build-go

build-go: ## Build bin/we-up only (embeds whatever is in ui/dist)
	$(GOBUILD) -o bin/we-up .

build-amd64: ui ## Build bin/we-up-linux-amd64
	GOOS=linux GOARCH=amd64 $(GOBUILD) -o bin/we-up-linux-amd64 .

build-arm64: ui ## Build bin/we-up-linux-arm64 (Raspberry Pi 4/5, most ARM boards)
	GOOS=linux GOARCH=arm64 $(GOBUILD) -o bin/we-up-linux-arm64 .

ui/node_modules: ui/package.json ui/package-lock.json
	cd ui && npm ci
	@touch $@

ui: ui/node_modules ## Build the web UI into ui/dist
	cd ui && npm run build

test: ## Run Go tests with the race detector
	go test -race ./...

check: ui/node_modules ## Check formatting, vet, type-check the UI, and test
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }
	go vet ./...
	cd ui && npm run typecheck
	go test -race ./...

fmt: ## Format Go code
	gofmt -w .

docker: ## Build the image chartester/we-up:latest locally (with the version stamped)
	docker build --build-arg VERSION=$(VERSION) -t chartester/we-up:latest .

clean: ## Remove build output (keeps ui/dist/.gitkeep)
	rm -rf bin
	find ui/dist -mindepth 1 ! -name .gitkeep -delete
