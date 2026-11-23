package account

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

const maxNameLength = 24

var (
	ErrNotFound    = errors.New("account not found")
	ErrInvalidName = errors.New("account name must be between 1 and 24 characters")
)

type Service interface {
	PostAccount(ctx context.Context, name string) (*Account, error)
	GetAccountByID(ctx context.Context, id string) (*Account, error)
	ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, uint64, error)
}

type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type accountService struct {
	repository Repository
}

func NewService(repo Repository) Service {
	return &accountService{repository: repo}
}

func (s *accountService) PostAccount(ctx context.Context, name string) (*Account, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxNameLength {
		return nil, ErrInvalidName
	}

	acc := &Account{
		ID:   uuid.Must(uuid.NewV7()).String(),
		Name: name,
	}
	if err := s.repository.PutAccount(ctx, *acc); err != nil {
		return nil, err
	}
	return acc, nil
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
