package account

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// fakeRepository is an in-memory Repository that records what the service asked for
type fakeRepository struct {
	accounts map[string]Account
	putErr   error
	getErr   error
	listErr  error
	countErr error

	getCalls  int
	lastSkip  uint64
	lastTake  uint64
	listCalls int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{accounts: map[string]Account{}}
}

func (r *fakeRepository) Close() {}

func (r *fakeRepository) PutAccount(ctx context.Context, acc Account) error {
	if r.putErr != nil {
		return r.putErr
	}
	r.accounts[acc.ID] = acc
	return nil
}

func (r *fakeRepository) GetAccountByID(ctx context.Context, id string) (*Account, error) {
	r.getCalls++
	if r.getErr != nil {
		return nil, r.getErr
	}
	acc, ok := r.accounts[id]
	if !ok {
		return nil, nil
	}
	return &acc, nil
}

func (r *fakeRepository) ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, error) {
	r.listCalls++
	r.lastSkip, r.lastTake = skip, take
	if r.listErr != nil {
		return nil, r.listErr
	}
	return []Account{}, nil
}

func (r *fakeRepository) CountAccounts(ctx context.Context) (uint64, error) {
	if r.countErr != nil {
		return 0, r.countErr
	}
	return uint64(len(r.accounts)), nil
}

func TestPostAccountNameValidation(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantErr  error
		wantName string
	}{
		{"empty", "", ErrInvalidName, ""},
		{"only spaces", "   ", ErrInvalidName, ""},
		{"only tabs and newlines", "\t\n", ErrInvalidName, ""},
		{"single character", "A", nil, "A"},
		{"trims surrounding spaces", "  Ana  ", nil, "Ana"},
		{"exactly 24 ASCII characters", strings.Repeat("a", 24), nil, strings.Repeat("a", 24)},
		{"25 ASCII characters", strings.Repeat("a", 25), ErrInvalidName, ""},
		// The limit is in characters, not bytes: "é" takes 2 bytes in UTF-8
		{"24 accented characters (48 bytes)", strings.Repeat("é", 24), nil, strings.Repeat("é", 24)},
		{"25 accented characters", strings.Repeat("é", 25), ErrInvalidName, ""},
		{"spaces do not count towards the limit when trimmed", "  " + strings.Repeat("a", 24) + "  ", nil, strings.Repeat("a", 24)},
		{"emoji", "Ana 🚀", nil, "Ana 🚀"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepository()
			s := NewService(repo)

			acc, err := s.PostAccount(context.Background(), tt.input)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if len(repo.accounts) != 0 {
					t.Fatalf("invalid account must not be stored")
				}
				return
			}
			if acc.Name != tt.wantName {
				t.Errorf("name = %q, want %q", acc.Name, tt.wantName)
			}
			if _, ok := repo.accounts[acc.ID]; !ok {
				t.Errorf("account was not stored")
			}
		})
	}
}

func TestPostAccountGeneratesUniqueUUIDv7(t *testing.T) {
	s := NewService(newFakeRepository())
	seen := map[string]bool{}
	for range 100 {
		acc, err := s.PostAccount(context.Background(), "Ana")
		if err != nil {
			t.Fatal(err)
		}
		id, err := uuid.Parse(acc.ID)
		if err != nil {
			t.Fatalf("id %q is not a UUID: %v", acc.ID, err)
		}
		if id.Version() != 7 {
			t.Fatalf("id version = %d, want 7", id.Version())
		}
		if seen[acc.ID] {
			t.Fatalf("duplicated id %s", acc.ID)
		}
		seen[acc.ID] = true
	}
}

func TestPostAccountRepositoryError(t *testing.T) {
	repo := newFakeRepository()
	repo.putErr = errors.New("db down")

	acc, err := NewService(repo).PostAccount(context.Background(), "Ana")

	if err == nil || acc != nil {
		t.Fatalf("got (%v, %v), want repository error", acc, err)
	}
}

func TestGetAccountByID(t *testing.T) {
	existing := Account{ID: uuid.Must(uuid.NewV7()).String(), Name: "Ana"}

	tests := []struct {
		name         string
		id           string
		repoErr      error
		wantErr      error
		wantAnyErr   bool
		wantRepoCall bool
	}{
		{name: "existing account", id: existing.ID, wantRepoCall: true},
		{name: "valid UUID that does not exist", id: uuid.NewString(), wantErr: ErrNotFound, wantRepoCall: true},
		// Invalid IDs never reach Postgres, which would fail with "invalid input syntax for type uuid"
		{name: "empty id", id: "", wantErr: ErrNotFound},
		{name: "not a UUID", id: "abc", wantErr: ErrNotFound},
		{name: "SQL injection attempt", id: "' OR '1'='1", wantErr: ErrNotFound},
		{name: "UUID with trailing garbage", id: existing.ID + "x", wantErr: ErrNotFound},
		{name: "repository error is not a not-found", id: existing.ID, repoErr: errors.New("db down"), wantAnyErr: true, wantRepoCall: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepository()
			repo.accounts[existing.ID] = existing
			repo.getErr = tt.repoErr

			acc, err := NewService(repo).GetAccountByID(context.Background(), tt.id)

			switch {
			case tt.wantAnyErr:
				if err == nil || errors.Is(err, ErrNotFound) {
					t.Fatalf("error = %v, want a non-NotFound error", err)
				}
			case !errors.Is(err, tt.wantErr):
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			case tt.wantErr == nil && acc.ID != existing.ID:
				t.Fatalf("got account %+v, want %+v", acc, existing)
			}
			if gotCall := repo.getCalls > 0; gotCall != tt.wantRepoCall {
				t.Errorf("repository called = %v, want %v", gotCall, tt.wantRepoCall)
			}
		})
	}
}

func TestListAccountsPageSize(t *testing.T) {
	tests := []struct {
		name     string
		skip     uint64
		take     uint64
		wantTake uint64
	}{
		{"take 0 uses the default", 0, 0, 100},
		{"take 0 with skip still uses the default", 10, 0, 100},
		{"take 1", 0, 1, 1},
		{"take 100 is allowed", 0, 100, 100},
		{"take above the maximum is capped", 0, 101, 100},
		{"huge take is capped", 0, ^uint64(0), 100},
		{"skip is passed through", 50, 10, 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepository()

			if _, _, err := NewService(repo).ListAccounts(context.Background(), tt.skip, tt.take); err != nil {
				t.Fatal(err)
			}

			if repo.lastTake != tt.wantTake || repo.lastSkip != tt.skip {
				t.Errorf("repository got skip=%d take=%d, want skip=%d take=%d", repo.lastSkip, repo.lastTake, tt.skip, tt.wantTake)
			}
		})
	}
}

func TestListAccountsErrors(t *testing.T) {
	t.Run("list error", func(t *testing.T) {
		repo := newFakeRepository()
		repo.listErr = errors.New("db down")
		if _, _, err := NewService(repo).ListAccounts(context.Background(), 0, 10); err == nil {
			t.Fatal("want error")
		}
	})
	t.Run("count error", func(t *testing.T) {
		repo := newFakeRepository()
		repo.countErr = errors.New("db down")
		if _, _, err := NewService(repo).ListAccounts(context.Background(), 0, 10); err == nil {
			t.Fatal("want error")
		}
	})
}
