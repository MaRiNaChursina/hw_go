#!/bin/sh
set -eu

cd /src
apk add --no-cache protobuf gcc musl-dev
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.1
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
export PATH="$(go env GOPATH)/bin:$PATH"
export CGO_ENABLED=1

protoc -I proto \
  --go_out=ledger --go_opt=paths=source_relative \
  --go-grpc_out=ledger --go-grpc_opt=paths=source_relative \
  proto/ledger/v1/ledger.proto
protoc -I proto \
  --go_out=gateway --go_opt=paths=source_relative \
  --go_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 \
  --go-grpc_out=gateway --go-grpc_opt=paths=source_relative \
  --go-grpc_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 \
  proto/ledger/v1/ledger.proto

for module in ledger gateway deploy; do
  printf '\n== %s: dependencies ==\n' "$module"
  (cd "/src/$module" && go mod tidy)
  printf '\n== %s: tests with race detector ==\n' "$module"
  (cd "/src/$module" && go test -race ./... -coverprofile=cover.out)
done
