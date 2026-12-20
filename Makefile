.PHONY: up down run worker test race integration bench profile cover cover-html mocks tidy

KAFKA_TOPIC ?= task-events

up:
	docker compose up -d --wait
	docker compose exec -T db psql -v ON_ERROR_STOP=1 -U tasktracker -d tasktracker < schema.sql
	docker compose exec -T kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server kafka:29092 \
		--create --if-not-exists --topic "$(KAFKA_TOPIC)" --partitions 4 --replication-factor 1

down:
	docker compose down

run:
	go run ./cmd/api

worker:
	go run ./cmd/worker

test:
	go test ./...

race:
	go test -race -count=1 ./...

integration:
	go test -race -tags=integration -run '^TestIntegration' -count=1 -v ./internal/kafka

bench:
	go test -trimpath -run='^$$' -bench='^BenchmarkEventBatch$$' -benchmem -cpu=4 -benchtime=3s ./internal/kafka

profile:
	mkdir -p profiles
	go test -trimpath -run='^$$' -bench='^BenchmarkEventBatch$$' -benchmem -cpu=4 -benchtime=5s \
		-o profiles/kafka.test -cpuprofile=profiles/cpu.pprof -memprofile=profiles/mem.pprof ./internal/kafka
	go tool pprof -top -nodecount=10 profiles/cpu.pprof
	go tool pprof -top -alloc_space -nodecount=10 profiles/mem.pprof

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
