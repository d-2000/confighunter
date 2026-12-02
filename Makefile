.PHONY: test build run migrate rotate-keys fmt vet

test:
	go test ./...

build:
	mkdir -p bin
	go build -o bin/server ./cmd/server
	go build -o bin/worker ./cmd/worker
	go build -o bin/probe ./cmd/probe
	go build -o bin/migrate ./cmd/migrate
	go build -o bin/rotate-keys ./cmd/rotate-keys

run:
	go run ./cmd/server

migrate:
	go run ./cmd/migrate

rotate-keys:
	go run ./cmd/rotate-keys

fmt:
	gofmt -w ./cmd ./internal

vet:
	go vet ./...
