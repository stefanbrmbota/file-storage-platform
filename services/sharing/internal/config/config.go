// Package config ucitava konfiguraciju sharing servisa iz env promenljivih (US-31).
package config

import (
	"errors"
	"net/url"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/envconfig"
)

// Config su podesavanja servisa. Ostale promenljive iz .env.example se dodaju
// ovde kad ih servis bude koristio.
type Config struct {
	Port string

	Neo4j Neo4j
}

// Neo4j su podesavanja konekcije na graf bazu (design poglavlje 2, T-36.1).
type Neo4j struct {
	// URI je adresa baze, npr. bolt://localhost:7687.
	URI string
	// User i Password su nalog za bazu; lozinka se nikad ne loguje.
	User     string
	Password string
	// Timeout je najduze cekanje na jedan upit ka bazi.
	Timeout time.Duration
	// StartupTimeout je koliko dugo servis pri pokretanju pokusava da se
	// poveze, jer se Neo4j sporo podize.
	StartupTimeout time.Duration
}

// allowedSchemes su seme koje Neo4j drajver prihvata (+s / +ssc su sa TLS-om).
var allowedSchemes = map[string]bool{
	"bolt": true, "bolt+s": true, "bolt+ssc": true,
	"neo4j": true, "neo4j+s": true, "neo4j+ssc": true,
}

// Load cita konfiguraciju; vraca gresku ako neka vrednost nije ispravna.
// Poruke o gresci sadrze samo ime promenljive, nikad vrednost.
func Load() (Config, error) {
	env := envconfig.New()
	cfg := Config{
		Port: env.String("SHARING_PORT", "8084"),
		Neo4j: Neo4j{
			URI:            env.String("SHARING_NEO4J_URI", "bolt://localhost:7687"),
			User:           env.String("SHARING_NEO4J_USER", "neo4j"),
			Password:       env.Required("SHARING_NEO4J_PASSWORD"),
			Timeout:        env.Duration("SHARING_NEO4J_TIMEOUT", 5*time.Second),
			StartupTimeout: env.Duration("SHARING_NEO4J_STARTUP_TIMEOUT", 60*time.Second),
		},
	}

	errs := []error{env.Err()}
	if u, err := url.Parse(cfg.Neo4j.URI); err != nil || !allowedSchemes[u.Scheme] || u.Host == "" {
		errs = append(errs, errors.New("config: SHARING_NEO4J_URI mora biti adresa oblika bolt://host:port"))
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
