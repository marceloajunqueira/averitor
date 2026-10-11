GO ?= go
NPM ?= npm

.PHONY: build test web image lint fmt

web:
	cd web && $(NPM) install && $(NPM) run build

build: web
	CGO_ENABLED=0 $(GO) build -o bin/craftero ./cmd/craftero

test:
	$(GO) test ./cmd/... ./internal/... ./tests/...

lint:
	$(GO) vet ./cmd/... ./internal/... ./tests/... ./web/
	cd web && $(NPM) run lint

fmt:
	gofmt -w cmd internal tests
	cd web && $(NPM) run format

image:
	docker build -f deploy/Dockerfile -t craftero:dev .
	docker build -f workspace-image/Dockerfile.base -t craftero-workspace-base:dev workspace-image
	docker build -f workspace-image/Dockerfile -t craftero-workspace:dev workspace-image
