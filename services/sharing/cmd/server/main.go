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

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/pkg/events/natsbus"
	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
	"github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/config"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/handler"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/repository"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/service"
)

func main() {
	// Bezbednosni log (US-70): nivo INFO, maskirane lozinke/tokeni/OTP, bez stack trace-a.
	logger := seclog.NewLogger(os.Stdout)
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("neispravna konfiguracija", "err", err)
		os.Exit(1)
	}

	// Povezivanje na Neo4j i pravljenje ogranicenja (T-36.1). Bez baze servis
	// ne moze da radi, pa se ne pokrece.
	store, err := repository.Connect(context.Background(), cfg.Neo4j, logger)
	if err != nil {
		logger.Error("neo4j nije dostupan", "err", err)
		os.Exit(1)
	}
	defer func() { _ = store.Close(context.Background()) }()

	// TLS izmedju servisa (US-68): sertifikat servera iz konfiguracije; bez njega HTTP.
	tlsCfg, err := tlsutil.FromEnv()
	if err != nil {
		logger.Error("neispravna TLS konfiguracija (TLS_CERT_FILE, TLS_KEY_FILE, TLS_CA_FILE)", "err", err)
		os.Exit(1)
	}

	// HTTPS klijent za pozive drugih servisa (US-68), deljen za Users i Files.
	// Users servis (S4): clan grupe i primalac deljenja se traze po mejlu.
	servicesHTTP, err := tlsutil.NewClient(tlsCfg.CAFile, cfg.RequestTimeout, logger)
	if err != nil {
		logger.Error("neispravan TLS_CA_FILE", "err", err)
		os.Exit(1)
	}
	users := client.NewUsersClient(cfg.UsersURL, cfg.InternalToken, cfg.RequestTimeout).WithHTTPClient(servicesHTTP)
	groups := service.NewGroups(store).WithUsers(users)

	// Files servis (S8): vlasnik, ime i tip resursa pre deljenja (T-37.1).
	files := client.NewFilesClient(cfg.FilesURL, cfg.InternalToken, cfg.RequestTimeout).WithHTTPClient(servicesHTTP)
	resources := service.NewResources(files, store, client.ErrResourceNotFound)
	shares := service.NewShares(store, resources, users)

	// Broker (US-46): Sharing salje share.granted i share.revoked (T-37.3) i
	// prima Files dogadjaje za stablo foldera (T-37.6). Servis se pokrece i kad
	// broker ne radi: veza, tok SHARING_EVENTS i potrosac se prave u pozadini,
	// a do tada se neposlati dogadjaji loguju.
	if cfg.NatsURL != "" {
		bus, err := natsbus.Connect(natsbus.Config{URL: cfg.NatsURL, Token: cfg.NatsToken, Name: "sharing"}, logger)
		if err != nil {
			logger.Error("neispravna konfiguracija brokera (NATS_URL)", "err", err)
			os.Exit(1)
		}
		defer bus.Close()
		bus.EnsureStreamInBackground(context.Background(), events.SourceSharing, 5*time.Second)
		shares.WithEvents(bus)
		stopTree := startTreeConsumer(context.Background(), bus, store, logger)
		defer stopTree()
	} else {
		logger.Warn("NATS_URL nije postavljen: dogadjaji deljenja se ne salju")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handler.Health(store))
	handler.RegisterGroups(mux, groups)
	handler.RegisterShares(mux, shares)
	handler.RegisterInternal(mux, shares, cfg.InternalToken)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           seclog.Recover(logger, mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("sharing service started", "port", cfg.Port, "neo4j", cfg.Neo4j.URI, "tls", tlsCfg.ServerEnabled())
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
	logger.Info("sharing service stopped")
}
