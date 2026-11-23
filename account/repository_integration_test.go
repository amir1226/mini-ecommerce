//go:build integration

package account

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amir1226/mini-ecommerce/internal/testutil"
	"github.com/google/uuid"
)

// Integration tests against a real Postgres. Run with the stack up:
//
//	go test -tags integration ./account/
//
// Override the server with TEST_ACCOUNT_DATABASE_URL.
const defaultTestDatabaseURL = "postgres://account:account@127.0.0.1:5433/account?sslmode=disable"

func newTestRepository(t *testing.T) Repository {
	t.Helper()
	dbURL := testutil.TempPostgresDB(t, testutil.Env("TEST_ACCOUNT_DATABASE_URL", defaultTestDatabaseURL), "up.sql")
	repo, err := NewPostgresRepository(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(repo.Close)
	return repo
}

func TestNewPostgresRepositoryUnreachable(t *testing.T) {
	// Port 1 is never a Postgres server: the constructor must fail (it pings), not return a broken repository
	repo, err := NewPostgresRepository("postgres://u:p@127.0.0.1:1/db?sslmode=disable&connect_timeout=2")
	if err == nil {
		repo.Close()
		t.Fatal("want error for unreachable database")
	}
}

func TestPostgresPutAndGetAccount(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	acc := Account{ID: uuid.Must(uuid.NewV7()).String(), Name: strings.Repeat("ñ", 24)}
	if err := repo.PutAccount(ctx, acc); err != nil {
		t.Fatalf("24 multibyte characters must fit in VARCHAR(24): %v", err)
	}

	got, err := repo.GetAccountByID(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != acc {
		t.Fatalf("got %+v, want %+v", got, acc)
	}
}

func TestPostgresGetMissingAccountReturnsNil(t *testing.T) {
	repo := newTestRepository(t)

	got, err := repo.GetAccountByID(context.Background(), uuid.NewString())

	if err != nil || got != nil {
		t.Fatalf("got (%v, %v), want (nil, nil)", got, err)
	}
}

func TestPostgresConstraints(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	acc := Account{ID: uuid.NewString(), Name: "Ana"}
	if err := repo.PutAccount(ctx, acc); err != nil {
		t.Fatal(err)
	}

	t.Run("duplicate id is rejected", func(t *testing.T) {
		if err := repo.PutAccount(ctx, Account{ID: acc.ID, Name: "Otra"}); err == nil {
			t.Fatal("want primary key violation")
		}
	})
	t.Run("name over 24 characters is rejected by the database", func(t *testing.T) {
		// The service validates this first; the column is the last line of defense
		if err := repo.PutAccount(ctx, Account{ID: uuid.NewString(), Name: strings.Repeat("a", 25)}); err == nil {
			t.Fatal("want value too long error")
		}
	})
	t.Run("non UUID id is rejected", func(t *testing.T) {
		if err := repo.PutAccount(ctx, Account{ID: "not-a-uuid", Name: "Ana"}); err == nil {
			t.Fatal("want invalid uuid error")
		}
	})
}

func TestPostgresListAndCountAccounts(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	t.Run("empty table", func(t *testing.T) {
		accounts, err := repo.ListAccounts(ctx, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		// An empty page must be an empty slice, not nil (it is serialized as [] not null)
		if accounts == nil || len(accounts) != 0 {
			t.Fatalf("accounts = %#v, want empty non-nil slice", accounts)
		}
		total, err := repo.CountAccounts(ctx)
		if err != nil || total != 0 {
			t.Fatalf("count = (%d, %v), want (0, nil)", total, err)
		}
	})

	// UUIDv7 ids are time ordered, so ORDER BY id returns them in creation order
	var ids []string
	for i := 0; i < 5; i++ {
		acc := Account{ID: uuid.Must(uuid.NewV7()).String(), Name: "Cuenta"}
		if err := repo.PutAccount(ctx, acc); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, acc.ID)
		time.Sleep(2 * time.Millisecond)
	}

	tests := []struct {
		name    string
		skip    uint64
		take    uint64
		wantIDs []string
	}{
		{"first page", 0, 2, ids[0:2]},
		{"middle page", 2, 2, ids[2:4]},
		{"last partial page", 4, 2, ids[4:5]},
		{"skip equal to total", 5, 2, []string{}},
		{"skip beyond total", 100, 2, []string{}},
		{"take larger than total", 0, 100, ids},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accounts, err := repo.ListAccounts(ctx, tt.skip, tt.take)
			if err != nil {
				t.Fatal(err)
			}
			if len(accounts) != len(tt.wantIDs) {
				t.Fatalf("got %d accounts, want %d", len(accounts), len(tt.wantIDs))
			}
			for i, acc := range accounts {
				if acc.ID != tt.wantIDs[i] {
					t.Errorf("accounts[%d] = %s, want %s", i, acc.ID, tt.wantIDs[i])
				}
			}
		})
	}

	total, err := repo.CountAccounts(ctx)
	if err != nil || total != 5 {
		t.Fatalf("count = (%d, %v), want (5, nil)", total, err)
	}
}

func TestPostgresCancelledContext(t *testing.T) {
	repo := newTestRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := repo.PutAccount(ctx, Account{ID: uuid.NewString(), Name: "Ana"}); err == nil {
		t.Fatal("want error with cancelled context")
	}
}

func TestServiceWithPostgres(t *testing.T) {
	s := NewService(newTestRepository(t))
	ctx := context.Background()

	created, err := s.PostAccount(ctx, "  Lucía Gómez  ")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAccountByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Lucía Gómez" {
		t.Errorf("name = %q, want trimmed name", got.Name)
	}

	accounts, total, err := s.ListAccounts(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(accounts) != 1 {
		t.Errorf("got %d accounts, total %d; want 1 and 1", len(accounts), total)
	}
}
