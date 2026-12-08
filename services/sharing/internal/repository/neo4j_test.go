package repository

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/config"
)

func TestSchemaStatements(t *testing.T) {
	joined := strings.Join(SchemaStatements, "\n")
	for _, want := range []string{
		"FOR (u:User) REQUIRE u.id IS UNIQUE",
		"FOR (r:Resource) REQUIRE r.id IS UNIQUE",
		"FOR (r:Resource) ON (r.ownerId)",
		"FOR (g:Group) REQUIRE g.id IS UNIQUE",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("nedostaje %q", want)
		}
	}
	for _, s := range SchemaStatements {
		if !strings.Contains(s, "IF NOT EXISTS") {
			t.Errorf("naredba nije idempotentna: %s", s)
		}
	}
}

// testStore se povezuje na pravu bazu; radi samo sa
//
//	SHARING_TEST_NEO4J_URI=bolt://localhost:7687 SHARING_TEST_NEO4J_PASSWORD=... go test ./internal/repository/
func testStore(t *testing.T) *Store {
	t.Helper()
	uri := os.Getenv("SHARING_TEST_NEO4J_URI")
	if uri == "" {
		t.Skip("SHARING_TEST_NEO4J_URI nije postavljen")
	}
	cfg := config.Neo4j{
		URI: uri, User: "neo4j", Password: os.Getenv("SHARING_TEST_NEO4J_PASSWORD"),
		Timeout: 10 * time.Second, StartupTimeout: 30 * time.Second,
	}
	st, err := Connect(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	return st
}

func TestConnectMigratePing(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	if err := st.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	// Drugo pokretanje ne sme da padne (IF NOT EXISTS).
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("ponovna migracija: %v", err)
	}

	res, err := neo4j.ExecuteQuery(ctx, st.driver, "SHOW CONSTRAINTS YIELD name RETURN name", nil, neo4j.EagerResultTransformer)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, r := range res.Records {
		name, _ := r.Get("name")
		have[name.(string)] = true
	}
	for _, want := range []string{"user_id_unique", "resource_id_unique", "group_id_unique"} {
		if !have[want] {
			t.Errorf("ogranicenje %s ne postoji (ima: %v)", want, have)
		}
	}
}
