GO ?= go
NPM ?= npm

.PHONY: build test web image lint fmt

web:
	cd web && $(NPM) install && $(NPM) run build

build: web
	CGO_ENABLED=0 $(GO) build -o bin/averitor ./cmd/averitor

test:
	$(GO) test ./cmd/... ./internal/... ./tests/...

lint:
	$(GO) vet ./cmd/... ./internal/... ./tests/... ./web/
	cd web && $(NPM) run lint

fmt:
	gofmt -w cmd internal tests
	cd web && $(NPM) run format

image:
	docker build -f deploy/Dockerfile -t averitor:dev .
	docker build -f workspace-image/Dockerfile.base -t averitor-workspace-base:dev workspace-image
	docker build -f workspace-image/Dockerfile -t averitor-workspace:dev workspace-image
