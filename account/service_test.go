package account

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const testSecret = "a-test-secret-that-is-long-enough-for-hs256"

// fakeRepository is an in-memory Repository that records what the service asked for
type fakeRepository struct {
	accounts map[string]Account
	hashes   map[string][]byte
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
	return &fakeRepository{accounts: map[string]Account{}, hashes: map[string][]byte{}}
}

func (r *fakeRepository) Close() {}

func (r *fakeRepository) PutAccount(ctx context.Context, acc Account, passwordHash []byte) error {
	if r.putErr != nil {
		return r.putErr
	}
	for _, a := range r.accounts {
		if a.Email == acc.Email {
			return ErrEmailTaken
		}
	}
	r.accounts[acc.ID] = acc
	r.hashes[acc.ID] = passwordHash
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

func (r *fakeRepository) GetCredentialsByEmail(ctx context.Context, email string) (*Account, []byte, error) {
	if r.getErr != nil {
		return nil, nil, r.getErr
	}
	for _, a := range r.accounts {
		if a.Email == email {
			return &a, r.hashes[a.ID], nil
		}
	}
	return nil, nil, nil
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

func testTokens(t *testing.T) *Tokens {
	t.Helper()
	tokens, err := NewTokens(testSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

// testService uses the cheapest bcrypt cost, so that tests stay fast
func testService(t *testing.T, repo Repository, adminEmails ...string) *accountService {
	t.Helper()
	return newService(repo, testTokens(t), adminEmails, bcrypt.MinCost)
}

const validPassword = "correct horse"

func TestRegisterValidation(t *testing.T) {
	tests := []struct {
		name, accName, email, password string
		wantErr                        error
	}{
		{"valid", "Ana", "ana@example.com", validPassword, nil},
		// Name
		{"empty name", "", "ana@example.com", validPassword, ErrInvalidName},
		{"name of only spaces", " \t\n", "ana@example.com", validPassword, ErrInvalidName},
		{"24 accented characters (48 bytes)", strings.Repeat("é", 24), "ana@example.com", validPassword, nil},
		{"25 characters", strings.Repeat("a", 25), "ana@example.com", validPassword, ErrInvalidName},
		// Email
		{"empty email", "Ana", "", validPassword, ErrInvalidEmail},
		{"email without @", "Ana", "ana.example.com", validPassword, ErrInvalidEmail},
		{"email without user", "Ana", "@example.com", validPassword, ErrInvalidEmail},
		{"email without domain", "Ana", "ana@", validPassword, ErrInvalidEmail},
		{"email with a display name", "Ana", "Ana <ana@example.com>", validPassword, ErrInvalidEmail},
		{"two addresses", "Ana", "ana@example.com, bob@example.com", validPassword, ErrInvalidEmail},
		{"email with spaces inside", "Ana", "ana torres@example.com", validPassword, ErrInvalidEmail},
		{"email of 254 characters", "Ana", strings.Repeat("a", 64) + "@" + strings.Repeat("b", 185) + ".com", validPassword, nil},
		{"email of 255 characters", "Ana", strings.Repeat("a", 64) + "@" + strings.Repeat("b", 186) + ".com", validPassword, ErrInvalidEmail},
		// Password
		{"empty password", "Ana", "ana@example.com", "", ErrInvalidPassword},
		{"7 characters", "Ana", "ana@example.com", "1234567", ErrInvalidPassword},
		{"8 characters", "Ana", "ana@example.com", "12345678", nil},
		// The minimum is in characters: 7 "ñ" are 14 bytes but still too short
		{"7 multibyte characters", "Ana", "ana@example.com", strings.Repeat("ñ", 7), ErrInvalidPassword},
		{"72 bytes", "Ana", "ana@example.com", strings.Repeat("a", 72), nil},
		// bcrypt ignores what comes after 72 bytes, so two passwords sharing
		// those bytes would both work: longer ones are rejected instead
		{"73 bytes", "Ana", "ana@example.com", strings.Repeat("a", 73), ErrInvalidPassword},
		{"spaces are part of the password", "Ana", "ana@example.com", "        ", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepository()
			session, err := testService(t, repo).Register(context.Background(), tt.accName, tt.email, tt.password)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if len(repo.accounts) != 0 {
					t.Fatal("an invalid account was stored")
				}
				return
			}
			if session.Token == "" || session.Account.ID == "" {
				t.Fatalf("session = %+v", session)
			}
		})
	}
}

func TestRegisterStoresANormalizedAccount(t *testing.T) {
	repo := newFakeRepository()
	session, err := testService(t, repo).Register(context.Background(), "  Ana Torres  ", "  Ana@Example.COM ", validPassword)
	if err != nil {
		t.Fatal(err)
	}

	acc := session.Account
	stored := repo.accounts[acc.ID]
	if stored != acc {
		t.Fatalf("stored %+v, returned %+v", stored, acc)
	}
	if acc.Name != "Ana Torres" || acc.Email != "ana@example.com" || acc.Role != RoleCustomer {
		t.Errorf("account = %+v", acc)
	}
	if id, err := uuid.Parse(acc.ID); err != nil || id.Version() != 7 {
		t.Errorf("id %q is not a UUIDv7", acc.ID)
	}
	hash := repo.hashes[acc.ID]
	if string(hash) == validPassword || bcrypt.CompareHashAndPassword(hash, []byte(validPassword)) != nil {
		t.Errorf("stored hash %q is not a bcrypt hash of the password", hash)
	}
}

func TestRegisterUsesBcryptDefaultCost(t *testing.T) {
	repo := newFakeRepository()
	if _, err := NewService(repo, testTokens(t), nil).Register(context.Background(), "Ana", "ana@example.com", validPassword); err != nil {
		t.Fatal(err)
	}
	for _, hash := range repo.hashes {
		if cost, err := bcrypt.Cost(hash); err != nil || cost != bcrypt.DefaultCost {
			t.Errorf("cost = %d (%v), want %d", cost, err, bcrypt.DefaultCost)
		}
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	s := testService(t, newFakeRepository())
	ctx := context.Background()
	if _, err := s.Register(ctx, "Ana", "ana@example.com", validPassword); err != nil {
		t.Fatal(err)
	}
	// Same address with different case and spaces
	if _, err := s.Register(ctx, "Otra Ana", " ANA@example.com", "another password"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("error = %v, want %v", err, ErrEmailTaken)
	}
}

func TestRegisterAdminEmails(t *testing.T) {
	s := testService(t, newFakeRepository(), " Admin@Example.com ", "", "boss@example.com")
	tests := []struct {
		email, wantRole string
	}{
		{"admin@example.com", RoleAdmin},
		{"BOSS@example.com", RoleAdmin},
		{"ana@example.com", RoleCustomer},
		// Only exact addresses match (the empty entry in the list matches nothing)
		{"admin@example.co", RoleCustomer},
	}
	for _, tt := range tests {
		t.Run(tt.email, func(t *testing.T) {
			session, err := s.Register(context.Background(), "X", tt.email, validPassword)
			if err != nil {
				t.Fatal(err)
			}
			if session.Account.Role != tt.wantRole {
				t.Errorf("role = %q, want %q", session.Account.Role, tt.wantRole)
			}
			claims, err := s.tokens.Verify(session.Token)
			if err != nil || claims.Role != tt.wantRole || claims.AccountID != session.Account.ID {
				t.Errorf("token claims = %+v (%v)", claims, err)
			}
		})
	}
}

func TestRegisterRepositoryError(t *testing.T) {
	repo := newFakeRepository()
	repo.putErr = errors.New("db down")
	session, err := testService(t, repo).Register(context.Background(), "Ana", "ana@example.com", validPassword)
	if err == nil || session != nil {
		t.Fatalf("got (%v, %v), want repository error", session, err)
	}
}

func TestLogin(t *testing.T) {
	repo := newFakeRepository()
	s := testService(t, repo)
	ctx := context.Background()
	registered, err := s.Register(ctx, "Ana", "ana@example.com", validPassword)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, email, password string
		wantErr               error
	}{
		{"right password", "ana@example.com", validPassword, nil},
		{"email in another case, with spaces", "  ANA@Example.com ", validPassword, nil},
		{"wrong password", "ana@example.com", "wrong password", ErrInvalidCredentials},
		{"password in another case", "ana@example.com", strings.ToUpper(validPassword), ErrInvalidCredentials},
		{"password with a trailing space", "ana@example.com", validPassword + " ", ErrInvalidCredentials},
		{"empty password", "ana@example.com", "", ErrInvalidCredentials},
		// Same error as a wrong password: the response must not reveal which emails exist
		{"unknown email", "nobody@example.com", validPassword, ErrInvalidCredentials},
		{"empty email", "", "", ErrInvalidCredentials},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session, err := s.Login(ctx, tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if session != nil {
					t.Fatal("a session was returned with the error")
				}
				return
			}
			if session.Account != registered.Account {
				t.Errorf("account = %+v, want %+v", session.Account, registered.Account)
			}
			claims, err := s.tokens.Verify(session.Token)
			if err != nil || claims.AccountID != registered.Account.ID {
				t.Errorf("token claims = %+v (%v)", claims, err)
			}
		})
	}

	t.Run("repository error is not invalid credentials", func(t *testing.T) {
		repo.getErr = errors.New("db down")
		defer func() { repo.getErr = nil }()
		if _, err := s.Login(ctx, "ana@example.com", validPassword); err == nil || errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("error = %v, want the repository error", err)
		}
	})
}

func TestLoginUnknownEmailComparesAHash(t *testing.T) {
	// With an unknown email the service still runs bcrypt against a dummy hash,
	// so that the time of the answer does not reveal whether the email exists
	s := testService(t, newFakeRepository())
	if cost, err := bcrypt.Cost(s.dummyHash); err != nil || cost != s.hashCost {
		t.Fatalf("dummy hash cost = %d (%v), want %d", cost, err, s.hashCost)
	}
}

func TestGetAccountByID(t *testing.T) {
	existing := Account{ID: uuid.Must(uuid.NewV7()).String(), Name: "Ana", Email: "ana@example.com", Role: RoleCustomer}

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

			acc, err := testService(t, repo).GetAccountByID(context.Background(), tt.id)

			switch {
			case tt.wantAnyErr:
				if err == nil || errors.Is(err, ErrNotFound) {
					t.Fatalf("error = %v, want a non-NotFound error", err)
				}
			case !errors.Is(err, tt.wantErr):
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			case tt.wantErr == nil && *acc != existing:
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

			if _, _, err := testService(t, repo).ListAccounts(context.Background(), tt.skip, tt.take); err != nil {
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
		if _, _, err := testService(t, repo).ListAccounts(context.Background(), 0, 10); err == nil {
			t.Fatal("want error")
		}
	})
	t.Run("count error", func(t *testing.T) {
		repo := newFakeRepository()
		repo.countErr = errors.New("db down")
		if _, _, err := testService(t, repo).ListAccounts(context.Background(), 0, 10); err == nil {
			t.Fatal("want error")
		}
	})
}
