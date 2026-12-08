package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/config"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/handler"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/objectstore"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/repository"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/service"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/pkg/events/natsbus"
	"github.com/stefanbrmbota/file-storage-platform/pkg/reqlog"
	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
	"github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil"
)

func main() {
	// Bezbednosni log (US-70): nivo INFO, maskirane lozinke/tokeni/OTP, bez stack trace-a.
	logger := seclog.NewLogger(os.Stdout)
	slog.SetDefault(logger)
	cfg := config.Load()

	// Connect to MongoDB and check that it answers before accepting requests.
	mongoClient, err := mongo.Connect(options.Client().ApplyURI(cfg.MongoURI))
	if err != nil {
		logger.Error("mongo connect failed", "err", err)
		os.Exit(1)
	}
	startCtx, cancelStart := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStart()
	if err := mongoClient.Ping(startCtx, nil); err != nil {
		logger.Error("mongo is not reachable", "err", err)
		os.Exit(1)
	}
	db := mongoClient.Database(cfg.MongoDB)

	folderRepo, err := repository.NewFolderRepository(startCtx, db)
	if err != nil {
		logger.Error("folder repository init failed", "err", err)
		os.Exit(1)
	}
	fileRepo, err := repository.NewFileRepository(startCtx, db)
	if err != nil {
		logger.Error("file repository init failed", "err", err)
		os.Exit(1)
	}
	folders := service.NewFolderService(folderRepo, fileRepo)

	// Connect to MinIO and create the bucket if needed.
	objects, err := objectstore.New(startCtx, objectstore.Config{
		Endpoint:  cfg.MinioEndpoint,
		AccessKey: cfg.MinioAccessKey,
		SecretKey: cfg.MinioSecretKey,
		Bucket:    cfg.MinioBucket,
		UseSSL:    cfg.MinioUseSSL,
	})
	if err != nil {
		logger.Error("object store init failed", "err", err)
		os.Exit(1)
	}

	if cfg.InternalToken == "" {
		logger.Warn("INTERNAL_TOKEN is not set: the Users service will refuse quota calls and uploads will fail")
	}
	// TLS between services (US-68): server certificate and the CA for outgoing calls.
	tlsCfg, err := tlsutil.FromEnv()
	if err != nil {
		logger.Error("invalid TLS configuration (TLS_CERT_FILE, TLS_KEY_FILE, TLS_CA_FILE)", "err", err)
		os.Exit(1)
	}
	// US-49: the HTTP client (connection pool, phase timeouts) is shared by all
	// calls to Users; each call then gets its own, shorter-or-equal deadline in
	// the client. The client's overall limit is the longest of those deadlines.
	usersHTTP, err := tlsutil.NewClient(tlsCfg.CAFile, max(cfg.RequestTimeout, cfg.QuotaReleaseTimeout), logger)
	if err != nil {
		logger.Error("invalid HTTP client for calls to other services (TLS_CA_FILE, FILES_REQUEST_TIMEOUT)", "err", err)
		os.Exit(1)
	}
	users := client.NewUsersClient(cfg.UsersServiceURL, cfg.InternalToken, cfg.RequestTimeout).
		WithReleaseTimeout(cfg.QuotaReleaseTimeout).
		WithHTTPClient(usersHTTP)
	// Sharing (S7, US-50): only adds the share list to folder contents. Files
	// does not wait for Sharing to start and works without it (fallback).
	if cfg.SharingServiceURL != "" {
		sharingHTTP, err := tlsutil.NewClient(tlsCfg.CAFile, cfg.SharingTimeout, logger)
		if err != nil {
			logger.Error("invalid HTTP client for the Sharing service (TLS_CA_FILE, FILES_SHARING_TIMEOUT)", "err", err)
			os.Exit(1)
		}
		folders.WithShares(client.NewSharingClient(cfg.SharingServiceURL, cfg.InternalToken, cfg.SharingTimeout).WithHTTPClient(sharingHTTP))
	} else {
		logger.Warn("SHARING_SERVICE_URL is not set: folder contents are shown without the share list")
	}
	files := service.NewFileService(folders, fileRepo, objects, users).
		WithFileTypes(service.NewFileTypePolicy(cfg.AllowedExtensions))

	// Message broker (US-46). Files se pokreće i kad broker ne radi: veza i tok
	// FILES_EVENTS se prave u pozadini, a do tada se neposlati događaji loguju.
	var bus *natsbus.Bus
	if cfg.NatsURL != "" {
		bus, err = natsbus.Connect(natsbus.Config{URL: cfg.NatsURL, Token: cfg.NatsToken, Name: "files"}, logger)
		if err != nil {
			logger.Error("invalid broker configuration (NATS_URL)", "err", err)
			os.Exit(1)
		}
		defer bus.Close()
		bus.EnsureStreamInBackground(context.Background(), events.SourceFiles, 5*time.Second)
		folders.WithEvents(bus)
		files.WithEvents(bus)
	} else {
		logger.Warn("NATS_URL is not set: events are not published")
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           seclog.Recover(logger, reqlog.RejectedInput(logger, handler.New(folders, files, cfg.MaxUploadBytes).WithInternalToken(cfg.InternalToken).Routes())),
		ReadHeaderTimeout: 5 * time.Second,
		// Uploads (and later downloads) of big files take time. WriteTimeout
		// counts from the end of the request headers to the end of the
		// response, so it must cover the whole upload, not only the reply.
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("files service started", "port", cfg.Port, "tls", tlsCfg.ServerEnabled())
		if err := tlsCfg.Listen(srv, logger); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("shutdown failed", "err", err)
	}
	if err := mongoClient.Disconnect(ctx); err != nil {
		logger.Error("mongo disconnect failed", "err", err)
	}
	logger.Info("files service stopped")
}
