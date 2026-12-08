module github.com/stefanbrmbota/file-storage-platform/services/sharing

go 1.27.3

require (
	github.com/neo4j/neo4j-go-driver/v6 v6.4.0
	github.com/stefanbrmbota/file-storage-platform/pkg/envconfig v0.0.0
	github.com/stefanbrmbota/file-storage-platform/pkg/events v0.0.0
	github.com/stefanbrmbota/file-storage-platform/pkg/seclog v0.0.0
	github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil v0.0.0
)

require (
	github.com/klauspost/compress v1.20.4 // indirect
	github.com/nats-io/nats.go v1.56.0 // indirect
	github.com/nats-io/nkeys v0.4.17 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/stefanbrmbota/file-storage-platform/pkg/envconfig => ../../pkg/envconfig

replace github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil => ../../pkg/tlsutil

replace github.com/stefanbrmbota/file-storage-platform/pkg/seclog => ../../pkg/seclog

replace github.com/stefanbrmbota/file-storage-platform/pkg/events => ../../pkg/events
