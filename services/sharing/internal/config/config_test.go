package config

import (
	"strings"
	"testing"
	"time"
)

func clearEnv(t *testing.T) {
	for _, k := range []string{"SHARING_PORT", "SHARING_NEO4J_URI", "SHARING_NEO4J_USER", "SHARING_NEO4J_PASSWORD",
		"SHARING_NEO4J_TIMEOUT", "SHARING_NEO4J_STARTUP_TIMEOUT"} {
		t.Setenv(k, "")
	}
}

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
