module cashcraft/gateway

go 1.22.0

require cashcraft/ledger v0.0.0

require google.golang.org/grpc v1.67.1

require google.golang.org/protobuf v1.35.1

require golang.org/x/crypto v0.29.0

require (
	golang.org/x/net v0.28.0 // indirect
	golang.org/x/sys v0.27.0 // indirect
	golang.org/x/text v0.20.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20240814211410-ddb44dafa142 // indirect
)

replace cashcraft/ledger => ../ledger
