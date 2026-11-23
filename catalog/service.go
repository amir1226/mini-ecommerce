package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// Price limits: prices are handled in cents, and orders store totals as NUMERIC(12,2)
const (
	MinPrice = 0.01
	MaxPrice = 1_000_000_000
)

var (
	ErrInvalidName  = errors.New("product name is required")
	ErrInvalidPrice = errors.New("product price must be between 0.01 and 1000000000")
	// Elasticsearch refuses pages beyond its max_result_window (10000 by default)
	ErrPaginationTooDeep = errors.New("skip + take must not exceed 10000")
)

type Service interface {
	PostProduct(ctx context.Context, name string, description string, price float64) (*Product, error)
	GetProduct(ctx context.Context, id string) (*Product, error)
	GetProducts(ctx context.Context, skip uint64, take uint64) ([]Product, uint64, error)
	GetProductsWithIDs(ctx context.Context, ids []string) ([]Product, error)
	SearchProducts(ctx context.Context, query string, skip uint64, take uint64) ([]Product, uint64, error)
}

type Product struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Price       float64 `json:"price"`
}

type catalogService struct {
	repository Repository
}

func NewService(repository Repository) Service {
	return &catalogService{
		repository: repository,
	}
}

func (s *catalogService) PostProduct(ctx context.Context, name string, description string, price float64) (*Product, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidName
	}
	// Written as a negated range so that NaN (which compares false with everything) is rejected too
	if !(price >= MinPrice && price <= MaxPrice) {
		return nil, ErrInvalidPrice
	}

	product := &Product{
		ID:          uuid.Must(uuid.NewV7()).String(),
		Name:        name,
		Description: description,
		Price:       price,
	}
	if err := s.repository.PutProduct(ctx, *product); err != nil {
		return nil, err
	}
	return product, nil
}

func (s *catalogService) GetProduct(ctx context.Context, id string) (*Product, error) {
	return s.repository.GetProductByID(ctx, id)
}

func (s *catalogService) GetProducts(ctx context.Context, skip uint64, take uint64) ([]Product, uint64, error) {
	take = normalizeTake(take)
	if err := checkResultWindow(skip, take); err != nil {
		return nil, 0, err
	}
	return s.repository.ListProducts(ctx, skip, take)
}

func (s *catalogService) GetProductsWithIDs(ctx context.Context, ids []string) ([]Product, error) {
	return s.repository.ListProductsWithIDs(ctx, ids)
}

func (s *catalogService) SearchProducts(ctx context.Context, query string, skip uint64, take uint64) ([]Product, uint64, error) {
	take = normalizeTake(take)
	if err := checkResultWindow(skip, take); err != nil {
		return nil, 0, err
	}
	return s.repository.SearchProducts(ctx, query, skip, take)
}

// normalizeTake enforces a default and maximum page size of 100
func normalizeTake(take uint64) uint64 {
	if take == 0 || take > 100 {
		return 100
	}
	return take
}

// maxResultWindow matches Elasticsearch's default index.max_result_window
const maxResultWindow = 10000

func checkResultWindow(skip uint64, take uint64) error {
	// Written as a subtraction so that a huge skip cannot overflow skip + take
	if skip > maxResultWindow-take {
		return ErrPaginationTooDeep
	}
	return nil
}
