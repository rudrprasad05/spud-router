SHELL := /bin/bash
# Fetch the Go version named in go.mod when the installed one is older.
export GOTOOLCHAIN := auto
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)
UI_DIST := internal/webui/dist

.PHONY: help setup dev-web ui fmt check test test-net test-image build build-linux image

help:
	@printf '%s\n' "make setup     install dashboard dependencies" \
	 "make build     dashboard and binary in bin/" \
	 "make check     gofmt, vet, type-check, eslint, script syntax" \
	 "make test      unit tests and updater tests (no root)" \
	 "make test-net  end-to-end routing tests in private network namespaces (no root)" \
	 "make test-image  the real container, fresh or as an update with OLD=<image>" \
	 "make dev-web   dashboard dev server; proxies /api to 127.0.0.1:8480" \
	 "make image     container image spudrouter:dev"

setup:
	cd web && npm ci --ignore-scripts

dev-web:
	cd web && npm run dev -- --host 127.0.0.1

# Files from earlier local builds stay in $(UI_DIST). Releases build from a fresh checkout.
ui:
	cd web && npm run build
	cp -r web/build/. $(UI_DIST)/

fmt:
	gofmt -w cmd internal
	cd web && npm run format

check:
	@test -z "$$(gofmt -l cmd internal)" || { echo "run make fmt"; exit 1; }
	go vet ./...
	scripts/check-private.sh
	bash -n scripts/test-netns.sh
	bash -n scripts/test-wan.sh
	bash -n scripts/test-guard.sh
	bash -n scripts/test-features.sh
	bash -n scripts/test-vpn.sh
	bash -n scripts/test-dns.sh
	bash -n scripts/test-tunnel.sh
	bash -n scripts/test-ports.sh
	bash -n scripts/demo.sh
	bash -n scripts/test-image.sh
	bash -n scripts/test-update.sh
	bash -n deploy/install.sh
	bash -n scripts/release/package.sh
	bash -n deploy/spudrouter-update
	sh -n deploy/spudrouter-early
	cd web && npm ci --ignore-scripts --dry-run >/dev/null && npm run check

test:
	go test ./...
	cd web && npm test
	scripts/test-update.sh

# The tests open the dashboard, so it has to be in the binary.
test-net: ui
	scripts/test-netns.sh

test-image: image
	scripts/test-image.sh

build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/spudrouter ./cmd/spudrouter

build-linux: ui
	for a in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -trimpath -ldflags "$(LDFLAGS)" -o bin/linux-$$a/spudrouter ./cmd/spudrouter || exit 1; done

image: build-linux
	docker build -t spudrouter:dev .
