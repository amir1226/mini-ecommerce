package order

import (
	"context"
	"errors"
	"math"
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
		// Postgres TIMESTAMPTZ keeps microseconds (and rounds); truncating here makes the
		// returned order identical to the one read back from the database
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
		AccountID: accountID,
		Products:  products,
	}

	total, err := calculateTotal(products)
	if err != nil {
		return nil, err
	}
	o.TotalPrice = total

	if err := s.repository.PutOrder(ctx, *o); err != nil {
		return nil, err
	}
	return o, nil
}

// ErrTotalTooLarge is returned when an order total does not fit in the
// orders.total_price NUMERIC(12,2) column
var ErrTotalTooLarge = errors.New("order total is too large")

// maxTotalCents is the largest NUMERIC(12,2) value, 9999999999.99, in cents
const maxTotalCents int64 = 999_999_999_999

// calculateTotal adds up price * quantity in integer cents, so that
// 3 x 0.10 is 0.30 and not 0.30000000000000004. It fails instead of
// overflowing when the total exceeds what the database can store.
func calculateTotal(products []OrderedProduct) (float64, error) {
	var total int64
	for _, p := range products {
		unit := math.Round(p.Price * 100)
		// Compare as float first: converting a huge float to int64 is undefined
		if unit < 0 || unit > float64(maxTotalCents) {
			return 0, ErrTotalTooLarge
		}
		cents, qty := int64(unit), int64(p.Quantity)
		// total + cents*qty > max, rearranged so that nothing can overflow
		if qty > 0 && cents > (maxTotalCents-total)/qty {
			return 0, ErrTotalTooLarge
		}
		total += cents * qty
	}
	return float64(total) / 100, nil
}

func (s *orderService) GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error) {
	if _, err := uuid.Parse(accountID); err != nil {
		// Not a valid UUID, so no orders can exist (and Postgres would reject the query)
		return []Order{}, nil
	}
	return s.repository.GetOrdersForAccount(ctx, accountID)
}
