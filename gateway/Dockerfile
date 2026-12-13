FROM golang:1.24-alpine AS builder
RUN apk add --no-cache protobuf
RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.1 && go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
WORKDIR /src
COPY ledger/go.mod ledger/go.mod
COPY gateway/go.mod gateway/go.mod
COPY deploy/go.mod deploy/go.mod
COPY proto/ proto/
RUN cd deploy && go mod download
COPY ledger/ ledger/
RUN protoc -I proto --go_out=ledger --go_opt=paths=source_relative --go-grpc_out=ledger --go-grpc_opt=paths=source_relative proto/ledger/v1/ledger.proto
COPY gateway/ gateway/
RUN protoc -I proto --go_out=gateway --go_opt=paths=source_relative --go_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 --go-grpc_out=gateway --go-grpc_opt=paths=source_relative --go-grpc_opt=Mledger/v1/ledger.proto=cashcraft/gateway/ledger/v1 proto/ledger/v1/ledger.proto
COPY deploy/ deploy/
RUN cd deploy && go mod tidy && CGO_ENABLED=0 go build -ldflags="-s -w" -o /gateway ./cmd/homework

FROM alpine:3.21
WORKDIR /app
COPY --from=builder /gateway /app/gateway
COPY deploy/migrations /app/migrations
EXPOSE 8080
ENTRYPOINT ["/app/gateway"]
