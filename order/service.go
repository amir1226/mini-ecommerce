package order

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Service interface {
	PostOrder(ctx context.Context, accountID string, products []OrderedProduct) (*Order, error)
	GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error)
}

type Order struct {
	ID         string           `json:"id"`
	CreatedAt  time.Time        `json:"created_at"`
	AccountID  string           `json:"account_id"`
	TotalPrice float64          `json:"total_price"`
	Products   []OrderedProduct `json:"products"`
}

type OrderedProduct struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Price       float64 `json:"price"`
	Quantity    uint32  `json:"quantity"`
}

type orderService struct {
	repository Repository
}

func NewService(repo Repository) Service {
	return &orderService{repository: repo}
}

func (s *orderService) PostOrder(ctx context.Context, accountID string, products []OrderedProduct) (*Order, error) {
	o := &Order{
		ID:        uuid.Must(uuid.NewV7()).String(),
		CreatedAt: time.Now().UTC(),
		AccountID: accountID,
		Products:  products,
	}

	o.TotalPrice = 0.0
	for _, p := range products {
		o.TotalPrice += p.Price * float64(p.Quantity)
	}

	if err := s.repository.PutOrder(ctx, *o); err != nil {
		return nil, err
	}
	return o, nil
}

func (s *orderService) GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error) {
	if _, err := uuid.Parse(accountID); err != nil {
		// Not a valid UUID, so no orders can exist (and Postgres would reject the query)
		return []Order{}, nil
	}
	return s.repository.GetOrdersForAccount(ctx, accountID)
}
