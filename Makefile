-include .env
export

COMPOSE = docker compose -f docker-compose.yml

.PHONY: proto build test migrate-up migrate-down compose-up compose-down logs

proto:
	protoc -I proto --go_out=ledger --go_opt=paths=source_relative --go-grpc_out=ledger --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto
	protoc -I proto --go_out=gateway --go_opt=paths=source_relative --go_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 --go-grpc_out=gateway --go-grpc_opt=paths=source_relative --go-grpc_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 proto/ledger/v1/ledger.proto

build: proto
	cd deploy && go build -o ../gateway-bin ./cmd/homework
	cd deploy && go build -o ../ledger-bin ./cmd/ledger

test: proto
	cd ledger && go test ./...
	cd gateway && go test ./...
	cd deploy && go test ./...

migrate-up:
	$(COMPOSE) up -d --wait db redis
	$(COMPOSE) run --rm --no-deps gateway up

migrate-down:
	$(COMPOSE) run --rm --no-deps gateway down

compose-up: migrate-up
	$(COMPOSE) up -d ledger gateway

compose-down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f gateway ledger db
