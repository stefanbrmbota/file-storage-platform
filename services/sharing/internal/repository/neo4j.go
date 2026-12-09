// Package repository je pristup graf bazi (Neo4j) za Sharing servis
// (US-36/US-37, design poglavlje 2).
package repository

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	neo4jconfig "github.com/neo4j/neo4j-go-driver/v6/neo4j/config"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/config"
)

// retryPause je pauza izmedju pokusaja povezivanja pri pokretanju.
const retryPause = 3 * time.Second

// SchemaStatements su ogranicenja i indeksi iz design 2.4, plus grupe (US-36).
// Ogranicenje jedinstvenosti automatski pravi indeks po id-ju, pa svaki upit
// brzo nalazi cvor. IF NOT EXISTS omogucava pokretanje vise puta.
var SchemaStatements = []string{
	"CREATE CONSTRAINT user_id_unique IF NOT EXISTS FOR (u:User) REQUIRE u.id IS UNIQUE",
	"CREATE CONSTRAINT resource_id_unique IF NOT EXISTS FOR (r:Resource) REQUIRE r.id IS UNIQUE",
	"CREATE INDEX resource_owner IF NOT EXISTS FOR (r:Resource) ON (r.ownerId)",
	"CREATE CONSTRAINT group_id_unique IF NOT EXISTS FOR (g:Group) REQUIRE g.id IS UNIQUE",
	"CREATE INDEX group_owner IF NOT EXISTS FOR (g:Group) ON (g.ownerId)",
	// Obradjeni dogadjaji iz brokera (T-37.6, design 4.4): kljuc je
	// "<potrosac>:<eventId>", pa jedinstvenost cini Claim atomicnim.
	"CREATE CONSTRAINT processed_event_key IF NOT EXISTS FOR (p:ProcessedEvent) REQUIRE p.key IS UNIQUE",
	"CREATE INDEX processed_event_at IF NOT EXISTS FOR (p:ProcessedEvent) ON (p.at)",
}

// ErrUnavailable znaci da baza ne odgovara.
var ErrUnavailable = errors.New("neo4j: baza nije dostupna")

// Store drzi drajver ka Neo4j-u.
type Store struct {
	driver  neo4j.Driver
	timeout time.Duration
}

// Connect pravi drajver, ceka da baza odgovori i pravi ogranicenja i indekse
// (Migrate). Neo4j se sporo podize, pa Connect pokusava ponovo dok ne istekne
// cfg.StartupTimeout ili ctx.
func Connect(ctx context.Context, cfg config.Neo4j, logger *slog.Logger) (*Store, error) {
	driver, err := neo4j.NewDriver(cfg.URI, neo4j.BasicAuth(cfg.User, cfg.Password, ""),
		func(c *neo4jconfig.Config) {
			c.SocketConnectTimeout = cfg.Timeout
			c.ConnectionAcquisitionTimeout = cfg.Timeout
		})
	if err != nil {
		return nil, fmt.Errorf("neo4j: drajver: %w", err)
	}
	st := &Store{driver: driver, timeout: cfg.Timeout}

	ctx, cancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	defer cancel()
	for attempt := 1; ; attempt++ {
		err = st.Ping(ctx)
		if err == nil {
			err = st.Migrate(ctx)
		}
		if err == nil {
			return st, nil
		}
		logger.Warn("povezivanje na Neo4j nije uspelo, novi pokusaj", "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
			_ = driver.Close(context.Background())
			return nil, fmt.Errorf("neo4j: povezivanje nije uspelo za %v: %w", cfg.StartupTimeout, err)
		case <-time.After(retryPause):
		}
	}
}

// Migrate pravi ogranicenja i indekse ako ne postoje.
func (st *Store) Migrate(ctx context.Context) error {
	for _, stmt := range SchemaStatements {
		qctx, cancel := context.WithTimeout(ctx, st.timeout)
		_, err := neo4j.ExecuteQuery(qctx, st.driver, stmt, nil, neo4j.EagerResultTransformer)
		cancel()
		if err != nil {
			return fmt.Errorf("neo4j: sema: %w", err)
		}
	}
	return nil
}

// Ping proverava da baza odgovara.
func (st *Store) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, st.timeout)
	defer cancel()
	if err := st.driver.VerifyConnectivity(ctx); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

// Close zatvara drajver i sve konekcije.
func (st *Store) Close(ctx context.Context) error {
	return st.driver.Close(ctx)
}
