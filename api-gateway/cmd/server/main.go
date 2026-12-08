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

	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/auth"
	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/config"
	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/cors"
	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/proxy"
	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/ratelimit"
	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/routes"
	"github.com/stefanbrmbota/file-storage-platform/api-gateway/internal/secheaders"
	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
	"github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil"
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

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	// Eksplicitna lista ruta (design 5.2); sve ostalo, ukljucujuci
	// /internal/..., vraca 404 (design 5.3, tacka 4). Rute koje nisu javne
	// traze ispravan, neopozvan JWT (T-30.5).
	// Pozivi servisa preko https (US-68): veruje se samo CA iz konfiguracije.
	upstreamTLS, err := tlsutil.ClientTLSConfig(cfg.UpstreamCAFile)
	if err != nil {
		logger.Error("neispravan CA za pozive servisa (GATEWAY_UPSTREAM_CA_FILE)", "err", err)
		os.Exit(1)
	}
	authTransport, err := tlsutil.NewTransport(cfg.UpstreamCAFile, logger)
	if err != nil {
		logger.Error("neispravan CA za pozive servisa (GATEWAY_UPSTREAM_CA_FILE)", "err", err)
		os.Exit(1)
	}
	authenticator := auth.New(cfg.JWTSecret, cfg.UsersURL, cfg.AuthTimeout, logger).WithTransport(authTransport)
	// Ogranicenje broja zahteva (US-63): javne rute po IP adresi, zasticene po korisniku.
	publicLimit := ratelimit.New(cfg.RateLimitPublicPerMin).WithLogger(logger)
	userLimit := ratelimit.New(cfg.RateLimitUserPerMin).WithLogger(logger)
	limits := routes.Limits{
		Public: func(h http.Handler) http.Handler { return publicLimit.Middleware(ratelimit.ByIP, h) },
		User:   func(h http.Handler) http.Handler { return userLimit.Middleware(ratelimit.ByUser, h) },
	}
	routes.Register(mux, map[routes.Service]http.Handler{
		routes.Users:         proxy.NewWithTLS(cfg.UsersURL, cfg.UpstreamTimeout, logger, upstreamTLS),
		routes.Files:         proxy.NewWithTLS(cfg.FilesURL, cfg.UpstreamTimeout, logger, upstreamTLS),
		routes.Sharing:       proxy.NewWithTLS(cfg.SharingURL, cfg.UpstreamTimeout, logger, upstreamTLS),
		routes.Notifications: proxy.NewWithTLS(cfg.NotificationsURL, cfg.UpstreamTimeout, logger, upstreamTLS),
		routes.Analytics:     proxy.NewWithTLS(cfg.AnalyticsURL, cfg.UpstreamTimeout, logger, upstreamTLS),
	}, authenticator, limits)
	// Provera da li je sesija klijenta i dalje vazeca (T-32.4): odgovara sam
	// gateway, posle provere tokena i opoziva.
	mux.Handle("GET /api/auth/session", authenticator.Require(limits.User(auth.SessionHandler())))

	// HTTPS izmedju klijenta i gateway-a (US-67).
	tlsCfg, err := config.LoadTLS()
	if err != nil {
		logger.Error("neispravna TLS konfiguracija", "err", err)
		os.Exit(1)
	}

	// Bezbednosna zaglavlja na svakom odgovoru, i na greskama (US-62, T-62.1).
	var handler http.Handler = secheaders.Middleware(cors.Middleware(cfg.CORSAllowedOrigins, mux))
	// Panic u obradi zahteva: 500 bez detalja i bez stack trace-a u logu (US-70).
	handler = seclog.Recover(logger, handler)
	if tlsCfg.Enabled() {
		handler = secheaders.HSTS(handler)
		// Healthcheck kontejnera ne zna za sertifikat, pa ima svoj HTTP port na 127.0.0.1.
		health := startHealthServer(tlsCfg.HealthPort, logger)
		defer health.Close()
	}
	srv := newServer(cfg, handler)

	go func() {
		logger.Info("gateway service started", "port", cfg.Port,
			"upstream_timeout", cfg.UpstreamTimeout.String(),
			"auth_timeout", cfg.AuthTimeout.String(),
			"read_header_timeout", cfg.ReadHeaderTimeout.String(),
			"idle_timeout", cfg.IdleTimeout.String(),
			"users", cfg.UsersURL.Host, "files", cfg.FilesURL.Host,
			"notifications", cfg.NotificationsURL.Host, "sharing", cfg.SharingURL.Host,
			"analytics", cfg.AnalyticsURL.Host,
			"cors_origins", cfg.CORSAllowedOrigins,
			"rate_limit_public_per_min", cfg.RateLimitPublicPerMin,
			"rate_limit_user_per_min", cfg.RateLimitUserPerMin,
			"tls", tlsCfg.Enabled(), "upstream_ca", cfg.UpstreamCAFile != "")
		if err := listen(srv, tlsCfg, logger); err != nil && !errors.Is(err, http.ErrServerClosed) {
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
	logger.Info("gateway service stopped")
}
