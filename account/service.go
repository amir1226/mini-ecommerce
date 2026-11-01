package account

import (
	"context"

	"github.com/google/uuid"
)

type Service interface {
	PostAccount(ctx context.Context, name string) (*Account, error)
	GetAccountByID(ctx context.Context, id string) (*Account, error)
	ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, error)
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
	acc := &Account{
		ID:   uuid.Must(uuid.NewV7()).String(),
		Name: name,
	}
	err := s.repository.PutAccount(ctx, *acc)
	if err != nil {
		return nil, err
	}
	return acc, nil
}

func (s *accountService) GetAccountByID(ctx context.Context, id string) (*Account, error) {
	acc, err := s.repository.GetAccountByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return acc, nil
}

func (s *accountService) ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, error) {
	if take > 100 || (skip == 0 && take == 0) {
		// Enforce a maximum limit of 100 accounts per request
		take = 100
	}

	accounts, err := s.repository.ListAccounts(ctx, skip, take)
	if err != nil {
		return nil, err
	}
	return accounts, nil
}
