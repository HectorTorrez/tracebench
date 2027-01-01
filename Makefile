.PHONY: start downloads build web test test-api test-web test-e2e smoke dev dev-api dev-web

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

start: build
	./bin/tracebench

build: web
	rm -rf apps/api/static/dist/*
	cp -R apps/web/dist/. apps/api/static/dist/
	mkdir -p bin
	go build -C apps/api -ldflags "-X main.version=$(VERSION)" -o ../../bin/tracebench .

downloads: build
	./scripts/downloads.sh "$(VERSION)"

web:
	pnpm install --frozen-lockfile --prefer-offline
	pnpm --filter tracebench-web build

test:
	$(MAKE) -j2 test-api test-web

test-api:
	test -z "$$(gofmt -l apps/api)"
	go vet -C apps/api ./... && go test -C apps/api $(GOTESTFLAGS) ./...

smoke:
	./bin/tracebench version
	./bin/tracebench test examples/refund-store/refund-store.tracebench.json

test-web:
	pnpm --filter tracebench-web test

test-e2e: build
	pnpm --filter tracebench-web test:e2e

dev:
	./scripts/dev.sh

dev-api:
	DB_PATH="$${DB_PATH:-$(CURDIR)/tracebench.db}" go run -C apps/api .

dev-web:
	pnpm --filter tracebench-web dev
