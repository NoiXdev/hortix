.PHONY: test test-integration test-e2e lint build image proto-tools proto-lint proto-gen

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

# Codegen tools are pinned and installed into the git-ignored .bin/, never
# globally and never into go.mod.
BUF_VERSION := v1.76.0
PROTOC_GEN_GO_VERSION := v1.36.12
PROTOC_GEN_GO_GRPC_VERSION := v1.6.2

proto-tools:
	GOBIN=$(CURDIR)/.bin go install github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
	GOBIN=$(CURDIR)/.bin go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	GOBIN=$(CURDIR)/.bin go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)

proto-lint: proto-tools
	cd proto && PATH=$(CURDIR)/.bin:$$PATH buf lint

proto-gen: proto-tools
	cd proto && PATH=$(CURDIR)/.bin:$$PATH buf generate
