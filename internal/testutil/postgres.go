// Package testutil contains helpers for integration tests.
package testutil

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"

	_ "github.com/lib/pq"
)

// Env returns the value of the environment variable key, or def when it is empty
func Env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// requireDBsEnv makes unreachable databases a test failure instead of a skip.
// CI sets it, so that a database that failed to start cannot turn the
// integration job green without running any test.
const requireDBsEnv = "REQUIRE_INTEGRATION_DBS"

// unreachable skips the test, or fails it when REQUIRE_INTEGRATION_DBS is set
func unreachable(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv(requireDBsEnv) != "" {
		t.Fatalf(format+" ("+requireDBsEnv+" is set)", args...)
	}
	t.Skipf(format, args...)
}

// RandomSuffix returns a short random hex string for unique test resource names
func RandomSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// TempPostgresDB creates an empty database on the server of baseURL, applies the
// schema file and returns the URL of the new database. The database is dropped
// when the test ends, so tests never touch existing data.
//
// The test is skipped if the server is not reachable (failed if
// REQUIRE_INTEGRATION_DBS is set), so that "go test -tags integration ./..."
// does not break when the stack is down.
func TempPostgresDB(t *testing.T, baseURL string, schemaFile string) string {
	t.Helper()

	admin, err := sql.Open("postgres", baseURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Ping(); err != nil {
		admin.Close()
		unreachable(t, "Postgres not reachable at %s (start it with docker compose up -d): %v", redact(baseURL), err)
	}

	name := "test_" + RandomSuffix(t)
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		admin.Close()
		t.Fatalf("creating database %s: %v", name, err)
	}
	t.Cleanup(func() {
		defer admin.Close()
		// FORCE closes connections a test may have left open
		if _, err := admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)"); err != nil {
			t.Errorf("dropping database %s: %v", name, err)
		}
	})

	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	dbURL := u.String()

	schema, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatalf("applying %s: %v", schemaFile, err)
	}

	return dbURL
}

// redact hides the password of a connection URL for log messages
func redact(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<invalid url>"
	}
	return fmt.Sprint(u.Redacted())
}
