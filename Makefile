.PHONY: build test race bench run up down lint

build:
	go build -o bin/gateway ./cmd/gateway
	go build -o bin/backend ./examples/backend

test:
	go test ./...

race:
	go test -race ./...

bench:
	go test -bench=. -benchmem ./internal/router ./internal/balancer

run: build
	./bin/gateway -config configs/gateway.example.yaml

up:
	docker compose up --build -d

down:
	docker compose down -v

lint:
	go vet ./...
