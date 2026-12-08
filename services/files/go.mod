module github.com/stefanbrmbota/file-storage-platform/services/files

go 1.27.3

require (
	github.com/google/uuid v1.6.0
	github.com/minio/minio-go/v7 v7.0.84
	github.com/stefanbrmbota/file-storage-platform/pkg/events v0.0.0
	github.com/stefanbrmbota/file-storage-platform/pkg/reqlog v0.0.0
	github.com/stefanbrmbota/file-storage-platform/pkg/seclog v0.0.0
	github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil v0.0.0
	go.mongodb.org/mongo-driver/v2 v2.3.0
)

require (
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/go-ini/ini v1.67.0 // indirect
	github.com/goccy/go-json v0.10.4 // indirect
	github.com/golang/snappy v1.0.0 // indirect
	github.com/klauspost/compress v1.20.4 // indirect
	github.com/klauspost/cpuid/v2 v2.2.9 // indirect
	github.com/minio/md5-simd v1.1.2 // indirect
	github.com/nats-io/nats.go v1.56.0 // indirect
	github.com/nats-io/nkeys v0.4.17 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/rs/xid v1.6.0 // indirect
	github.com/xdg-go/pbkdf2 v1.0.0 // indirect
	github.com/xdg-go/scram v1.1.2 // indirect
	github.com/xdg-go/stringprep v1.0.4 // indirect
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/stefanbrmbota/file-storage-platform/pkg/reqlog => ../../pkg/reqlog

replace github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil => ../../pkg/tlsutil

replace github.com/stefanbrmbota/file-storage-platform/pkg/events => ../../pkg/events

replace github.com/stefanbrmbota/file-storage-platform/pkg/seclog => ../../pkg/seclog
