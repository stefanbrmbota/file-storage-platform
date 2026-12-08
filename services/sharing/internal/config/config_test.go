package config

import (
	"strings"
	"testing"
	"time"
)

func clearEnv(t *testing.T) {
	for _, k := range []string{"SHARING_PORT", "SHARING_NEO4J_URI", "SHARING_NEO4J_USER", "SHARING_NEO4J_PASSWORD",
		"SHARING_NEO4J_TIMEOUT", "SHARING_NEO4J_STARTUP_TIMEOUT", "USERS_SERVICE_URL", "FILES_SERVICE_URL", "SHARING_REQUEST_TIMEOUT", "NATS_URL", "NATS_TOKEN"} {
		t.Setenv(k, "")
	}
	t.Setenv("INTERNAL_TOKEN", testInternalToken)
}

const testInternalToken = "interni-token-interni-token-interni-1"

func TestDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("SHARING_NEO4J_PASSWORD", "tajna-lozinka")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Neo4j{URI: "bolt://localhost:7687", User: "neo4j", Password: "tajna-lozinka",
		Timeout: 5 * time.Second, StartupTimeout: 60 * time.Second}
	if cfg.Port != "8084" || cfg.Neo4j != want {
		t.Errorf("cfg = %+v", cfg)
	}
	if cfg.UsersURL != "http://localhost:8081" || cfg.RequestTimeout != 5*time.Second || cfg.InternalToken != testInternalToken {
		t.Errorf("users=%q timeout=%v", cfg.UsersURL, cfg.RequestTimeout)
	}
	if cfg.FilesURL != "http://localhost:8082" {
		t.Errorf("files=%q", cfg.FilesURL)
	}
	if cfg.NatsURL != "" {
		t.Errorf("broker treba da bude iskljucen kad NATS_URL nije zadat: %q", cfg.NatsURL)
	}
}

func TestInternalTokenRules(t *testing.T) {
	clearEnv(t)
	t.Setenv("SHARING_NEO4J_PASSWORD", "x")
	t.Setenv("INTERNAL_TOKEN", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "INTERNAL_TOKEN") {
		t.Errorf("bez tokena: %v", err)
	}
	t.Setenv("INTERNAL_TOKEN", "kratak-token")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "INTERNAL_TOKEN") {
		t.Errorf("kratak token: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "kratak-token") {
		t.Errorf("greska otkriva token: %v", err)
	}
}

func TestPasswordRequired(t *testing.T) {
	clearEnv(t)
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "SHARING_NEO4J_PASSWORD") {
		t.Fatalf("ocekivana greska za lozinku, dobijeno %v", err)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := map[string]struct{ key, value string }{
		"uri bez seme":    {"SHARING_NEO4J_URI", "localhost:7687"},
		"uri http":        {"SHARING_NEO4J_URI", "http://neo4j:7474"},
		"uri bez hosta":   {"SHARING_NEO4J_URI", "bolt://"},
		"timeout":         {"SHARING_NEO4J_TIMEOUT", "abc"},
		"startup timeout": {"SHARING_NEO4J_STARTUP_TIMEOUT", "0s"},
		"users url":       {"USERS_SERVICE_URL", "users:8081"},
		"files url":       {"FILES_SERVICE_URL", "ftp://files:8082"},
		"nats url":        {"NATS_URL", "http://nats:4222"},
		"request timeout": {"SHARING_REQUEST_TIMEOUT", "x"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("SHARING_NEO4J_PASSWORD", "tajna-lozinka")
			t.Setenv(c.key, c.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), c.key) {
				t.Fatalf("ocekivana greska za %s, dobijeno %v", c.key, err)
			}
			if strings.Contains(err.Error(), "tajna-lozinka") {
				t.Errorf("greska otkriva lozinku: %v", err)
			}
		})
	}
}

func TestTLSSchemeAllowed(t *testing.T) {
	clearEnv(t)
	t.Setenv("SHARING_NEO4J_PASSWORD", "x")
	t.Setenv("SHARING_NEO4J_URI", "bolt+s://neo4j:7687")
	if _, err := Load(); err != nil {
		t.Fatalf("bolt+s odbijen: %v", err)
	}
}
