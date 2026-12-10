ifneq (,$(wildcard ./.env))
    include .env
endif

HOST_PORT ?= 8080
NIGHT_FILE ?= testdata/Night_Watch_Night_0.json
REPLAY_URL ?= http://localhost:$(HOST_PORT)

GO_IMAGE := golang:1.26-alpine
GO_CACHE_DIR := /tmp/nightwatch-go
UID_GID := $(shell id -u):$(shell id -g)

.PHONY: build up down test race replay

build:
	docker build --target test .
	docker compose build

up:
	docker compose up -d --build

down:
	docker compose down

test:
	@mkdir -p $(GO_CACHE_DIR)/pkg $(GO_CACHE_DIR)/cache
	docker run --rm -u $(UID_GID) \
		-v "$(CURDIR):/app" \
		-v "$(GO_CACHE_DIR)/pkg:/go/pkg" \
		-v "$(GO_CACHE_DIR)/cache:/tmp/gocache" \
		-w /app -e GOCACHE=/tmp/gocache -e CGO_ENABLED=0 \
		$(GO_IMAGE) go test -v -count=1 ./...

race:
	@mkdir -p $(GO_CACHE_DIR)/pkg $(GO_CACHE_DIR)/cache
	docker run --rm \
		-v "$(CURDIR):/app" \
		-v "$(GO_CACHE_DIR)/pkg:/go/pkg" \
		-v "$(GO_CACHE_DIR)/cache:/tmp/gocache" \
		-w /app -e GOCACHE=/tmp/gocache -e CGO_ENABLED=1 \
		$(GO_IMAGE) sh -c "apk add --no-cache gcc musl-dev >/dev/null && go test -race -v -count=1 ./..."

replay:
	@mkdir -p $(GO_CACHE_DIR)/pkg $(GO_CACHE_DIR)/cache
	docker run --rm --network host -u $(UID_GID) \
		-v "$(CURDIR):/app" \
		-v "$(GO_CACHE_DIR)/pkg:/go/pkg" \
		-v "$(GO_CACHE_DIR)/cache:/tmp/gocache" \
		-w /app -e GOCACHE=/tmp/gocache -e CGO_ENABLED=0 \
		$(GO_IMAGE) go run ./cmd/replay -url "$(REPLAY_URL)" -file "$(NIGHT_FILE)"
