ifneq (,$(wildcard ./.env))
    include .env
endif

APP_PORT ?= 127.0.0.1:8080
NIGHT_FILE ?= testdata/Night_Watch_Night_0.json

APP_PORT_UNQUOTED := $(patsubst "%",%,$(APP_PORT))
APP_PORT_CLEAN := $(patsubst 0.0.0.0:%,127.0.0.1:%,$(APP_PORT_UNQUOTED))
ifeq ($(findstring :,$(APP_PORT_CLEAN)),)
    REPLAY_HOST_PORT := 127.0.0.1:$(APP_PORT_CLEAN)
else
    REPLAY_HOST_PORT := $(APP_PORT_CLEAN)
endif
REPLAY_URL ?= http://$(REPLAY_HOST_PORT)

GO_IMAGE := golang:1.26-alpine
GO_CACHE_DIR := /tmp/nightwatch-go
UID_GID := $(shell id -u):$(shell id -g)

.PHONY: dev prod build up down test race replay

dev:
	BACKEND_DOCKERFILE=Dockerfile.dev APP_VOLUME=.:/app docker compose up -d --build

prod:
	BACKEND_DOCKERFILE=Dockerfile.prod APP_VOLUME=/app/tmp docker compose up -d --build

build:
	docker build -f Dockerfile.prod --target test .
	BACKEND_DOCKERFILE=Dockerfile.prod APP_VOLUME=/app/tmp docker compose build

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
