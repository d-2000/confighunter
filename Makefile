.PHONY: test build run migrate rotate-keys bootstrap-admin verify-backup fmt vet

test:
	go test ./...

build:
	mkdir -p bin
	go build -o bin/server ./cmd/server
	go build -o bin/worker ./cmd/worker
	go build -o bin/probe ./cmd/probe
	go build -o bin/migrate ./cmd/migrate
	go build -o bin/rotate-keys ./cmd/rotate-keys
	go build -o bin/bootstrap-admin ./cmd/bootstrap-admin
	go build -o bin/verify-backup ./cmd/verify-backup

run:
	go run ./cmd/server

migrate:
	go run ./cmd/migrate

rotate-keys:
	go run ./cmd/rotate-keys

bootstrap-admin:
	go run ./cmd/bootstrap-admin

fmt:
	gofmt -w ./cmd ./internal

vet:
	go vet ./...

verify-backup:
	go run ./cmd/verify-backup
