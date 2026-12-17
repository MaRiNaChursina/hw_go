#!/bin/sh
set -eu

# Run from the repository root in a Go container with Docker socket mounted.
apk add --no-cache gcc musl-dev protobuf
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.1
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
export PATH="$PATH:$(go env GOPATH)/bin"

protoc -I proto --go_out=ledger --go_opt=paths=source_relative --go-grpc_out=ledger --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto
protoc -I proto --go_out=gateway --go_opt=paths=source_relative --go_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 --go-grpc_out=gateway --go-grpc_opt=paths=source_relative --go-grpc_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 proto/ledger/v1/ledger.proto

cd deploy
go mod tidy
go test -tags=integration -race ./storage -v
