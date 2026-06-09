.PHONY: up down run test cover cover-html mocks tidy

up:
	docker compose up -d

down:
	docker compose down

run:
	go run ./cmd/api

test:
	go test ./...

cover:
	go test -covermode=atomic \
		-coverpkg=./internal/domain/...,./internal/service/...,./internal/transport/... \
		-coverprofile=coverage.out \
		./internal/domain/... ./internal/service/... ./internal/transport/...
	go tool cover -func=coverage.out | tail -n 1

cover-html: cover
	go tool cover -html=coverage.out -o coverage.html

mocks:
	go generate ./...

tidy:
	go mod tidy
