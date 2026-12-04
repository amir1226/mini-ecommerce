package account

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const (
	maxNameLength = 24
	// maxEmailLength is the longest address SMTP accepts
	maxEmailLength    = 254
	minPasswordLength = 8
	// maxPasswordBytes is the most bcrypt reads: longer passwords would be
	// silently cut, so they are rejected
	maxPasswordBytes = 72
)

var (
	ErrNotFound           = errors.New("account not found")
	ErrInvalidName        = errors.New("account name must be between 1 and 24 characters")
	ErrInvalidEmail       = errors.New("invalid email address")
	ErrInvalidPassword    = errors.New("password must have at least 8 characters and at most 72 bytes")
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
)

type Service interface {
	Register(ctx context.Context, name, email, password string) (*Session, error)
	Login(ctx context.Context, email, password string) (*Session, error)
	GetAccountByID(ctx context.Context, id string) (*Account, error)
	ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, uint64, error)
}

type Account struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// Session is a logged in account with the token that identifies it
type Session struct {
	Account   Account
	Token     string
	ExpiresAt time.Time
}

type accountService struct {
	repository  Repository
	tokens      *Tokens
	adminEmails map[string]bool
	hashCost    int
	// dummyHash is compared on logins with an unknown email, so that they take as
	// long as the ones with a wrong password and do not reveal which emails exist
	dummyHash []byte
}

// NewService returns the account service. Accounts registered with an email in
// adminEmails get the admin role.
func NewService(repo Repository, tokens *Tokens, adminEmails []string) Service {
	return newService(repo, tokens, adminEmails, bcrypt.DefaultCost)
}

// newService lets tests use a cheaper bcrypt cost
func newService(repo Repository, tokens *Tokens, adminEmails []string, hashCost int) *accountService {
	admins := map[string]bool{}
	for _, e := range adminEmails {
		if e = normalizeEmail(e); e != "" {
			admins[e] = true
		}
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("not the password of anyone"), hashCost)
	if err != nil {
		panic(err) // only fails for an invalid cost, a programming error
	}
	return &accountService{repository: repo, tokens: tokens, adminEmails: admins, hashCost: hashCost, dummyHash: dummy}
}

func (s *accountService) Register(ctx context.Context, name, email, password string) (*Session, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxNameLength {
		return nil, ErrInvalidName
	}
	email = normalizeEmail(email)
	if !validEmail(email) {
		return nil, ErrInvalidEmail
	}
	if len([]rune(password)) < minPasswordLength || len(password) > maxPasswordBytes {
		return nil, ErrInvalidPassword
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.hashCost)
	if err != nil {
		return nil, err
	}
	role := RoleCustomer
	if s.adminEmails[email] {
		role = RoleAdmin
	}
	acc := Account{
		ID:    uuid.Must(uuid.NewV7()).String(),
		Name:  name,
		Email: email,
		Role:  role,
	}
	// A taken email is detected by the unique constraint, not by a previous
	// lookup, so two registrations at the same time cannot both succeed
	if err := s.repository.PutAccount(ctx, acc, hash); err != nil {
		return nil, err
	}
	return s.newSession(acc)
}

func (s *accountService) Login(ctx context.Context, email, password string) (*Session, error) {
	acc, hash, err := s.repository.GetCredentialsByEmail(ctx, normalizeEmail(email))
	if err != nil {
		return nil, err
	}
	if acc == nil {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return nil, ErrInvalidCredentials
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return nil, ErrInvalidCredentials
	}
	return s.newSession(*acc)
}

func (s *accountService) newSession(acc Account) (*Session, error) {
	token, expires, err := s.tokens.Issue(acc)
	if err != nil {
		return nil, err
	}
	return &Session{Account: acc, Token: token, ExpiresAt: expires}, nil
}

func (s *accountService) GetAccountByID(ctx context.Context, id string) (*Account, error) {
	if _, err := uuid.Parse(id); err != nil {
		// Not a valid UUID, so it cannot exist (and Postgres would reject the query)
		return nil, ErrNotFound
	}
	acc, err := s.repository.GetAccountByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if acc == nil {
		return nil, ErrNotFound
	}
	return acc, nil
}

func (s *accountService) ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, uint64, error) {
	// Enforce a default and maximum limit of 100 accounts per request
	if take == 0 || take > 100 {
		take = 100
	}

	accounts, err := s.repository.ListAccounts(ctx, skip, take)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.repository.CountAccounts(ctx)
	if err != nil {
		return nil, 0, err
	}
	return accounts, total, nil
}

// normalizeEmail makes addresses that differ only in case or surrounding spaces equal
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// validEmail accepts a bare address (user@domain), without a display name
func validEmail(email string) bool {
	if len(email) > maxEmailLength {
		return false
	}
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email && strings.Contains(email, "@")
}
