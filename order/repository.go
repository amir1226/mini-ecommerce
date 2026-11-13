package order

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
)

type Repository interface {
	Close()
	PutOrder(ctx context.Context, o Order) error
	GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error)
}

type postgresRepository struct {
	db *sql.DB
}

func NewPostgresRepository(url string) (Repository, error) {
	db, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	// sql.Open does not connect; Ping verifies the database is reachable
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &postgresRepository{db: db}, nil
}

func (r *postgresRepository) Close() {
	r.db.Close()
}

func (r *postgresRepository) PutOrder(ctx context.Context, o Order) (err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
			return
		}
		err = tx.Commit()
	}()

	_, err = tx.ExecContext(
		ctx,
		"INSERT INTO orders (id, created_at, account_id, total_price) VALUES ($1, $2, $3, $4)",
		o.ID,
		o.CreatedAt,
		o.AccountID,
		o.TotalPrice,
	)
	if err != nil {
		return err
	}

	// Bulk insert of ordered products using COPY
	stmt, err := tx.PrepareContext(ctx, pq.CopyIn("order_products", "order_id", "product_id", "quantity"))
	if err != nil {
		return err
	}
	for _, p := range o.Products {
		if _, err = stmt.ExecContext(ctx, o.ID, p.ID, p.Quantity); err != nil {
			stmt.Close()
			return err
		}
	}
	if _, err = stmt.ExecContext(ctx); err != nil {
		stmt.Close()
		return err
	}
	return stmt.Close()
}

// GetOrdersForAccount returns the orders of an account. Ordered products only
// contain ID and Quantity; name, description and price come from the catalog service.
func (r *postgresRepository) GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error) {
	rows, err := r.db.QueryContext(
		ctx,
		`SELECT o.id, o.created_at, o.account_id, o.total_price, op.product_id, op.quantity
		FROM orders o
		JOIN order_products op ON o.id = op.order_id
		WHERE o.account_id = $1
		ORDER BY o.id`,
		accountID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	orders := []Order{}
	for rows.Next() {
		var o Order
		var p OrderedProduct
		if err := rows.Scan(&o.ID, &o.CreatedAt, &o.AccountID, &o.TotalPrice, &p.ID, &p.Quantity); err != nil {
			return nil, err
		}

		// Rows are ordered by order id, so products of the same order are contiguous
		if n := len(orders); n > 0 && orders[n-1].ID == o.ID {
			orders[n-1].Products = append(orders[n-1].Products, p)
			continue
		}
		o.Products = []OrderedProduct{p}
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return orders, nil
}
