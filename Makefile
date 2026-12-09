.PHONY: test test-integration test-e2e lint build image web-deps web-build web-test web-lint web-e2e api-gen proto-tools proto-lint proto-gen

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

# build embeds the real web UI; scripts/build-with-web.sh swaps it in for the
# committed placeholder internal/web/dist/index.html around go build and always
# puts the placeholder back (also on failure or Ctrl-C).
build: web-build
	scripts/build-with-web.sh "$(LDFLAGS)"

# The web UI in web/. npm ci runs only when node_modules is missing; run it
# yourself after changing package-lock.json.
web-deps:
	@test -d web/node_modules || (cd web && npm ci)

web-build: web-deps
	cd web && npm run build

web-test: web-deps
	cd web && npm test

web-lint: web-deps
	cd web && npm run lint

# Browser flows (Playwright, web/e2e) against the real binary: the suite runs
# `make build` once, then starts a hub of its own per test. No Docker needed;
# Chromium is: `cd web && npx playwright install chromium`.
web-e2e: web-deps
	cd web && npm run e2e

# Regenerates web/src/api/schema.d.ts from `hortix openapi`. Run it after
# changing an API shape and commit the result; CI fails on a stale schema.
api-gen: web-deps
	cd web && npm run api:gen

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
