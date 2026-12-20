.PHONY: up down run test cover cover-html mocks tidy

up:
	docker compose up -d --wait

down:
	docker compose down

run:
	go run ./cmd/api

test:
	go test ./...

cover:
	go test -count=1 -covermode=atomic -coverprofile=coverage.out \
		$$(go list ./... | grep -v '/mock$$')
	@go tool cover -func=coverage.out | awk '/^total:/ {print; ok = ($$3 + 0 >= 60)} \
		END {if (!ok) {print "Minimum coverage: 60%"; exit 1}}'

cover-html: cover
	go tool cover -html=coverage.out -o coverage.html

mocks:
	go generate ./...

tidy:
	go mod tidy
