//go:build integration

package account

import (
	"context"
	"errors"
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

// newAccount returns a valid account with a unique email
func newAccount(name string) Account {
	id := uuid.Must(uuid.NewV7()).String()
	return Account{ID: id, Name: name, Email: id + "@example.com", Role: RoleCustomer}
}

var testHash = []byte("$2a$04$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234")

func TestPostgresPutAndGetAccount(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	acc := newAccount(strings.Repeat("ñ", 24))
	acc.Role = RoleAdmin
	if err := repo.PutAccount(ctx, acc, testHash); err != nil {
		t.Fatalf("24 multibyte characters must fit in VARCHAR(24): %v", err)
	}

	got, err := repo.GetAccountByID(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != acc {
		t.Fatalf("got %+v, want %+v", got, acc)
	}

	gotAcc, gotHash, err := repo.GetCredentialsByEmail(ctx, acc.Email)
	if err != nil {
		t.Fatal(err)
	}
	if gotAcc == nil || *gotAcc != acc || string(gotHash) != string(testHash) {
		t.Fatalf("credentials = (%+v, %q), want (%+v, %q)", gotAcc, gotHash, acc, testHash)
	}
}

func TestPostgresGetMissingAccountReturnsNil(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	got, err := repo.GetAccountByID(ctx, uuid.NewString())
	if err != nil || got != nil {
		t.Fatalf("by id: got (%v, %v), want (nil, nil)", got, err)
	}
	acc, hash, err := repo.GetCredentialsByEmail(ctx, "nobody@example.com")
	if err != nil || acc != nil || hash != nil {
		t.Fatalf("by email: got (%v, %q, %v), want (nil, nil, nil)", acc, hash, err)
	}
}

func TestPostgresConstraints(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	acc := newAccount("Ana")
	if err := repo.PutAccount(ctx, acc, testHash); err != nil {
		t.Fatal(err)
	}

	t.Run("duplicate email is ErrEmailTaken", func(t *testing.T) {
		other := newAccount("Otra")
		other.Email = acc.Email
		if err := repo.PutAccount(ctx, other, testHash); !errors.Is(err, ErrEmailTaken) {
			t.Fatalf("error = %v, want %v", err, ErrEmailTaken)
		}
	})
	t.Run("duplicate id is not ErrEmailTaken", func(t *testing.T) {
		other := newAccount("Otra")
		other.ID = acc.ID
		if err := repo.PutAccount(ctx, other, testHash); err == nil || errors.Is(err, ErrEmailTaken) {
			t.Fatalf("error = %v, want a primary key violation", err)
		}
	})
	t.Run("name over 24 characters is rejected by the database", func(t *testing.T) {
		// The service validates this first; the column is the last line of defense
		if err := repo.PutAccount(ctx, newAccount(strings.Repeat("a", 25)), testHash); err == nil {
			t.Fatal("want value too long error")
		}
	})
	t.Run("email in upper case is rejected by the database", func(t *testing.T) {
		// Otherwise the unique constraint would let Ana@x.com and ana@x.com both in
		other := newAccount("Ana")
		other.Email = strings.ToUpper(other.Email)
		if err := repo.PutAccount(ctx, other, testHash); err == nil {
			t.Fatal("want check constraint violation")
		}
	})
	t.Run("unknown role is rejected by the database", func(t *testing.T) {
		other := newAccount("Ana")
		other.Role = "superuser"
		if err := repo.PutAccount(ctx, other, testHash); err == nil {
			t.Fatal("want check constraint violation")
		}
	})
	t.Run("non UUID id is rejected", func(t *testing.T) {
		other := newAccount("Ana")
		other.ID = "not-a-uuid"
		if err := repo.PutAccount(ctx, other, testHash); err == nil {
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
		acc := newAccount("Cuenta")
		if err := repo.PutAccount(ctx, acc, testHash); err != nil {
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

	if err := repo.PutAccount(ctx, newAccount("Ana"), testHash); err == nil {
		t.Fatal("want error with cancelled context")
	}
}

func TestServiceWithPostgres(t *testing.T) {
	s := testService(t, newTestRepository(t), "lucia@example.com")
	ctx := context.Background()

	registered, err := s.Register(ctx, "  Lucía Gómez  ", "Lucia@Example.com", validPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, "Otra", "LUCIA@example.com", validPassword); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("second registration: error = %v, want %v", err, ErrEmailTaken)
	}

	session, err := s.Login(ctx, "lucia@example.com", validPassword)
	if err != nil {
		t.Fatal(err)
	}
	want := Account{ID: registered.Account.ID, Name: "Lucía Gómez", Email: "lucia@example.com", Role: RoleAdmin}
	if session.Account != want {
		t.Errorf("logged in as %+v, want %+v", session.Account, want)
	}
	if _, err := s.Login(ctx, "lucia@example.com", "wrong password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password: error = %v", err)
	}

	got, err := s.GetAccountByID(ctx, want.ID)
	if err != nil || *got != want {
		t.Errorf("got (%+v, %v), want %+v", got, err, want)
	}
	accounts, total, err := s.ListAccounts(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(accounts) != 1 || accounts[0] != want {
		t.Errorf("got %+v, total %d; want [%+v] and 1", accounts, total, want)
	}
}
