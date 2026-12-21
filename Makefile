.DEFAULT_GOAL := build

# Exported, because compose.yaml reads it too.
export VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test vet run docker up down

build:
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/rummi-q ./cmd

test:
	go test -race ./...

vet:
	go vet ./...

run: build
	./bin/rummi-q

docker:
	docker build --build-arg VERSION=$(VERSION) -t rummi-q .

up:
	docker compose up --build

# Keeps the Redis volume.
down:
	docker compose down
