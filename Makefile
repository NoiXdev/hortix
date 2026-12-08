.PHONY: test test-integration test-e2e lint build image

VERSION ?= $(shell sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' version.json)
LDFLAGS := -X github.com/noixdev/hortix/internal/buildinfo.Version=$(VERSION)

# Unit tests only: integration and e2e suites sit behind build tags.
test:
	go test -race -cover ./...

test-integration:
	go test -race -tags integration -timeout 900s ./...

test-e2e:
	go test -tags e2e -timeout 1200s ./e2e/...

lint:
	golangci-lint run ./...

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/hortix ./cmd/hortix

image:
	docker build --build-arg VERSION=$(VERSION) -t hortix:dev .
