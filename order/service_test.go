package order

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/amir1226/mini-ecommerce/order/pb"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakeRepository is an in-memory Repository
type fakeRepository struct {
	orders   []Order
	putErr   error
	getErr   error
	getCalls int
}

func (r *fakeRepository) Close() {}

func (r *fakeRepository) PutOrder(ctx context.Context, o Order) error {
	if r.putErr != nil {
		return r.putErr
	}
	r.orders = append(r.orders, o)
	return nil
}

func (r *fakeRepository) GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error) {
	r.getCalls++
	if r.getErr != nil {
		return nil, r.getErr
	}
	out := []Order{}
	for _, o := range r.orders {
		if o.AccountID == accountID {
			// Like Postgres, only ID and quantity are stored for each product
			products := make([]OrderedProduct, len(o.Products))
			for i, p := range o.Products {
				products[i] = OrderedProduct{ID: p.ID, Quantity: p.Quantity}
			}
			o.Products = products
			out = append(out, o)
		}
	}
	return out, nil
}

func TestCalculateTotal(t *testing.T) {
	tests := []struct {
		name     string
		products []OrderedProduct
		want     float64
		wantErr  error
	}{
		{"no products", nil, 0, nil},
		{"single product", []OrderedProduct{{Price: 50.5, Quantity: 2}}, 101, nil},
		{"several products", []OrderedProduct{{Price: 50.5, Quantity: 2}, {Price: 20, Quantity: 1}}, 121, nil},
		// The classic float bug: 0.1 * 3 = 0.30000000000000004
		{"3 x 0.10", []OrderedProduct{{Price: 0.1, Quantity: 3}}, 0.3, nil},
		{"0.10 + 0.20", []OrderedProduct{{Price: 0.1, Quantity: 1}, {Price: 0.2, Quantity: 1}}, 0.3, nil},
		{"many cents add up exactly", []OrderedProduct{{Price: 0.01, Quantity: 1_000_000}}, 10_000, nil},
		{"price with more than 2 decimals rounds per unit", []OrderedProduct{{Price: 0.015, Quantity: 2}}, 0.04, nil},
		{"real catalog prices", []OrderedProduct{{Price: 1899.99, Quantity: 1}, {Price: 89.90, Quantity: 1}, {Price: 59.90, Quantity: 1}}, 2049.79, nil},
		{"exactly the maximum total", []OrderedProduct{{Price: 9_999_999_999.99, Quantity: 1}}, 9_999_999_999.99, nil},
		{"one cent above the maximum", []OrderedProduct{{Price: 9_999_999_999.99, Quantity: 1}, {Price: 0.01, Quantity: 1}}, 0, ErrTotalTooLarge},
		// 1e9 * 100 cents * MaxInt32 overflows int64; it must fail, not wrap around
		{"price x quantity would overflow int64", []OrderedProduct{{Price: 1e9, Quantity: math.MaxInt32}}, 0, ErrTotalTooLarge},
		{"huge price", []OrderedProduct{{Price: math.MaxFloat64, Quantity: 1}}, 0, ErrTotalTooLarge},
		{"infinite price", []OrderedProduct{{Price: math.Inf(1), Quantity: 1}}, 0, ErrTotalTooLarge},
		{"negative price", []OrderedProduct{{Price: -1, Quantity: 1}}, 0, ErrTotalTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := calculateTotal(tt.products)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("total = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPostOrder(t *testing.T) {
	repo := &fakeRepository{}
	accountID := uuid.NewString()
	before := time.Now().UTC().Truncate(time.Microsecond)

	o, err := NewService(repo).PostOrder(context.Background(), accountID, []OrderedProduct{
		{ID: "p1", Price: 0.1, Quantity: 3},
	})

	if err != nil {
		t.Fatal(err)
	}
	if id, err := uuid.Parse(o.ID); err != nil || id.Version() != 7 {
		t.Errorf("id %q is not a UUIDv7", o.ID)
	}
	if o.CreatedAt.Before(before) || o.CreatedAt.Location() != time.UTC {
		t.Errorf("createdAt = %v, want a UTC time after %v", o.CreatedAt, before)
	}
	if o.CreatedAt.Nanosecond()%1000 != 0 {
		t.Errorf("createdAt = %v has sub-microsecond precision that Postgres would round", o.CreatedAt)
	}
	if o.TotalPrice != 0.3 || o.AccountID != accountID {
		t.Errorf("got %+v", o)
	}
	if len(repo.orders) != 1 || repo.orders[0].ID != o.ID {
		t.Errorf("order was not stored")
	}
}

func TestServicePostOrderErrors(t *testing.T) {
	t.Run("total too large is not stored", func(t *testing.T) {
		repo := &fakeRepository{}
		_, err := NewService(repo).PostOrder(context.Background(), uuid.NewString(), []OrderedProduct{
			{ID: "p1", Price: 1e9, Quantity: 100},
		})
		if !errors.Is(err, ErrTotalTooLarge) {
			t.Fatalf("error = %v, want ErrTotalTooLarge", err)
		}
		if len(repo.orders) != 0 {
			t.Fatal("order must not be stored")
		}
	})
	t.Run("repository error", func(t *testing.T) {
		repo := &fakeRepository{putErr: errors.New("db down")}
		if _, err := NewService(repo).PostOrder(context.Background(), uuid.NewString(), []OrderedProduct{{ID: "p", Price: 1, Quantity: 1}}); err == nil {
			t.Fatal("want error")
		}
	})
}

func TestGetOrdersForAccountInvalidIDs(t *testing.T) {
	for _, id := range []string{"", "abc", "' OR 1=1 --", uuid.NewString() + "0"} {
		t.Run(id, func(t *testing.T) {
			repo := &fakeRepository{}

			orders, err := NewService(repo).GetOrdersForAccount(context.Background(), id)

			if err != nil || orders == nil || len(orders) != 0 {
				t.Fatalf("got (%v, %v), want an empty non-nil list", orders, err)
			}
			// Postgres would fail with "invalid input syntax for type uuid"
			if repo.getCalls != 0 {
				t.Error("invalid ids must not reach the repository")
			}
		})
	}
}

func TestMergeQuantities(t *testing.T) {
	item := func(id string, qty uint32) *pb.PostOrderRequest_OrderProduct {
		return &pb.PostOrderRequest_OrderProduct{ProductId: id, Quantity: qty}
	}

	tests := []struct {
		name     string
		products []*pb.PostOrderRequest_OrderProduct
		wantQty  map[string]uint32
		wantIDs  []string
		wantCode codes.Code
	}{
		{name: "nil list", products: nil, wantCode: codes.InvalidArgument},
		{name: "empty list", products: []*pb.PostOrderRequest_OrderProduct{}, wantCode: codes.InvalidArgument},
		{name: "single product", products: []*pb.PostOrderRequest_OrderProduct{item("a", 2)}, wantQty: map[string]uint32{"a": 2}, wantIDs: []string{"a"}},
		{
			name:     "repeated product is merged and keeps first position",
			products: []*pb.PostOrderRequest_OrderProduct{item("b", 1), item("a", 1), item("b", 2)},
			wantQty:  map[string]uint32{"a": 1, "b": 3},
			wantIDs:  []string{"b", "a"},
		},
		{name: "zero quantity", products: []*pb.PostOrderRequest_OrderProduct{item("a", 1), item("b", 0)}, wantCode: codes.InvalidArgument},
		{name: "empty product id", products: []*pb.PostOrderRequest_OrderProduct{item("", 1)}, wantCode: codes.InvalidArgument},
		{name: "nil item", products: []*pb.PostOrderRequest_OrderProduct{nil}, wantCode: codes.InvalidArgument},
		{name: "maximum quantity", products: []*pb.PostOrderRequest_OrderProduct{item("a", math.MaxInt32)}, wantQty: map[string]uint32{"a": math.MaxInt32}, wantIDs: []string{"a"}},
		{name: "quantity above the INT column", products: []*pb.PostOrderRequest_OrderProduct{item("a", math.MaxInt32+1)}, wantCode: codes.InvalidArgument},
		{name: "merged quantities above the maximum", products: []*pb.PostOrderRequest_OrderProduct{item("a", math.MaxInt32), item("a", 1)}, wantCode: codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qty, ids, err := mergeQuantities(tt.products)

			if status.Code(err) != tt.wantCode {
				t.Fatalf("code = %v (%v), want %v", status.Code(err), err, tt.wantCode)
			}
			if tt.wantCode != codes.OK {
				return
			}
			if len(qty) != len(tt.wantQty) {
				t.Fatalf("quantities = %v, want %v", qty, tt.wantQty)
			}
			for id, q := range tt.wantQty {
				if qty[id] != q {
					t.Errorf("quantity[%s] = %d, want %d", id, qty[id], q)
				}
			}
			if len(ids) != len(tt.wantIDs) {
				t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
			}
			for i := range ids {
				if ids[i] != tt.wantIDs[i] {
					t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
				}
			}
		})
	}
}
