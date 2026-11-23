//go:build integration

package order

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/amir1226/mini-ecommerce/internal/testutil"
	"github.com/google/uuid"
)

// Integration tests against a real Postgres. Run with the stack up:
//
//	go test -tags integration ./order/
//
// Override the server with TEST_ORDER_DATABASE_URL.
const defaultTestDatabaseURL = "postgres://orders:orders@127.0.0.1:5434/orders?sslmode=disable"

// newTestRepository returns a repository on a fresh database, plus a raw
// connection to inspect the tables directly
func newTestRepository(t *testing.T) (Repository, *sql.DB) {
	t.Helper()
	dbURL := testutil.TempPostgresDB(t, testutil.Env("TEST_ORDER_DATABASE_URL", defaultTestDatabaseURL), "up.sql")
	repo, err := NewPostgresRepository(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(repo.Close)
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return repo, db
}

func newOrder(accountID string, products ...OrderedProduct) Order {
	return Order{
		ID:         uuid.Must(uuid.NewV7()).String(),
		CreatedAt:  time.Now().UTC(),
		AccountID:  accountID,
		TotalPrice: 10,
		Products:   products,
	}
}

func count(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPostgresPutAndGetOrders(t *testing.T) {
	repo, _ := newTestRepository(t)
	ctx := context.Background()
	acc := uuid.NewString()

	first := newOrder(acc, OrderedProduct{ID: "p1", Quantity: 1}, OrderedProduct{ID: "p2", Quantity: 3})
	time.Sleep(2 * time.Millisecond) // UUIDv7 ids are time ordered
	second := newOrder(acc, OrderedProduct{ID: "p1", Quantity: 2})
	second.TotalPrice = 0.3
	for _, o := range []Order{first, second} {
		if err := repo.PutOrder(ctx, o); err != nil {
			t.Fatal(err)
		}
	}

	orders, err := repo.GetOrdersForAccount(ctx, acc)
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 2 || orders[0].ID != first.ID || orders[1].ID != second.ID {
		t.Fatalf("got %+v, want both orders in creation order", orders)
	}
	if len(orders[0].Products) != 2 || len(orders[1].Products) != 1 {
		t.Errorf("products were not grouped by order: %+v", orders)
	}
	got := map[string]uint32{}
	for _, p := range orders[0].Products {
		got[p.ID] = p.Quantity
	}
	if got["p1"] != 1 || got["p2"] != 3 {
		t.Errorf("first order products = %v", got)
	}
	if orders[1].TotalPrice != 0.3 {
		t.Errorf("total = %v, want 0.3 stored exactly by NUMERIC(12,2)", orders[1].TotalPrice)
	}
	// TIMESTAMPTZ keeps microseconds and rounds (not truncates) the nanoseconds of Go times
	if !orders[0].CreatedAt.Equal(first.CreatedAt.Round(time.Microsecond)) {
		t.Errorf("createdAt = %v, want %v", orders[0].CreatedAt, first.CreatedAt)
	}
}

func TestPostgresGetOrdersIsolation(t *testing.T) {
	repo, _ := newTestRepository(t)
	ctx := context.Background()
	mine, other := uuid.NewString(), uuid.NewString()
	if err := repo.PutOrder(ctx, newOrder(other, OrderedProduct{ID: "p", Quantity: 1})); err != nil {
		t.Fatal(err)
	}

	orders, err := repo.GetOrdersForAccount(ctx, mine)

	if err != nil {
		t.Fatal(err)
	}
	if orders == nil || len(orders) != 0 {
		t.Fatalf("orders = %#v, want an empty non-nil slice (other accounts' orders must not leak)", orders)
	}
}

func TestPostgresPutOrderIsAtomic(t *testing.T) {
	tests := []struct {
		name     string
		products []OrderedProduct
	}{
		// The service merges repeated products; the primary key is the last line of defense
		{"repeated product violates the primary key", []OrderedProduct{{ID: "p", Quantity: 1}, {ID: "p", Quantity: 2}}},
		{"zero quantity violates the check constraint", []OrderedProduct{{ID: "p", Quantity: 0}}},
		{"quantity above INT range", []OrderedProduct{{ID: "p", Quantity: 1 << 31}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, db := newTestRepository(t)

			if err := repo.PutOrder(context.Background(), newOrder(uuid.NewString(), tt.products...)); err == nil {
				t.Fatal("want error")
			}

			// The order row was inserted first: the transaction must roll it back
			if n := count(t, db, "orders"); n != 0 {
				t.Errorf("%d orphan orders left after a failed insert", n)
			}
			if n := count(t, db, "order_products"); n != 0 {
				t.Errorf("%d orphan order products left", n)
			}
		})
	}
}

func TestPostgresPutOrderConstraints(t *testing.T) {
	repo, _ := newTestRepository(t)
	ctx := context.Background()
	o := newOrder(uuid.NewString(), OrderedProduct{ID: "p", Quantity: 1})
	if err := repo.PutOrder(ctx, o); err != nil {
		t.Fatal(err)
	}

	t.Run("duplicate order id", func(t *testing.T) {
		if err := repo.PutOrder(ctx, o); err == nil {
			t.Fatal("want primary key violation")
		}
	})
	t.Run("total above NUMERIC(12,2)", func(t *testing.T) {
		big := newOrder(uuid.NewString(), OrderedProduct{ID: "p", Quantity: 1})
		big.TotalPrice = 1e10
		if err := repo.PutOrder(ctx, big); err == nil {
			t.Fatal("want numeric field overflow")
		}
	})
	t.Run("order without products is stored", func(t *testing.T) {
		// The server rejects it before; the repository itself does not need products.
		// It is not returned by GetOrdersForAccount, which joins with order_products.
		empty := newOrder(uuid.NewString())
		if err := repo.PutOrder(ctx, empty); err != nil {
			t.Fatal(err)
		}
		orders, err := repo.GetOrdersForAccount(ctx, empty.AccountID)
		if err != nil || len(orders) != 0 {
			t.Fatalf("got (%v, %v), want no orders", orders, err)
		}
	})
}

func TestPostgresManyProductsInOneOrder(t *testing.T) {
	repo, _ := newTestRepository(t)
	ctx := context.Background()
	acc := uuid.NewString()

	// COPY is used for the bulk insert of products
	products := make([]OrderedProduct, 500)
	for i := range products {
		products[i] = OrderedProduct{ID: uuid.NewString(), Quantity: uint32(i + 1)}
	}
	if err := repo.PutOrder(ctx, newOrder(acc, products...)); err != nil {
		t.Fatal(err)
	}

	orders, err := repo.GetOrdersForAccount(ctx, acc)
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 1 || len(orders[0].Products) != 500 {
		t.Fatalf("got %d orders with %d products, want 1 with 500", len(orders), len(orders[0].Products))
	}
}

func TestServiceWithPostgres(t *testing.T) {
	repo, _ := newTestRepository(t)
	s := NewService(repo)
	ctx := context.Background()
	acc := uuid.NewString()

	created, err := s.PostOrder(ctx, acc, []OrderedProduct{{ID: "p", Price: 0.1, Quantity: 3}})
	if err != nil {
		t.Fatal(err)
	}
	orders, err := s.GetOrdersForAccount(ctx, acc)
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 1 || orders[0].ID != created.ID || orders[0].TotalPrice != 0.3 {
		t.Fatalf("got %+v, want the created order with total 0.3", orders)
	}
	// What PostOrder returned must be what is read back later
	if !orders[0].CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("createdAt read back = %v, returned on creation = %v", orders[0].CreatedAt, created.CreatedAt)
	}
}
