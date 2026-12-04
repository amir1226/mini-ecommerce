package account

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"
)

type Repository interface {
	Close()
	// PutAccount stores a new account; ErrEmailTaken if its email is in use
	PutAccount(ctx context.Context, acc Account, passwordHash []byte) error
	GetAccountByID(ctx context.Context, id string) (*Account, error)
	// GetCredentialsByEmail returns the account and its password hash, or nil if
	// no account has that (normalized) email
	GetCredentialsByEmail(ctx context.Context, email string) (*Account, []byte, error)
	ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, error)
	CountAccounts(ctx context.Context) (uint64, error)
}

// uniqueViolation is the Postgres error code of a broken unique constraint
const uniqueViolation = "23505"

const accountColumns = "id, name, email, role"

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

func (r *postgresRepository) PutAccount(ctx context.Context, acc Account, passwordHash []byte) error {
	_, err := r.db.ExecContext(ctx,
		"INSERT INTO accounts (id, name, email, password_hash, role) VALUES ($1, $2, $3, $4, $5)",
		acc.ID, acc.Name, acc.Email, string(passwordHash), acc.Role)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == uniqueViolation && pqErr.Constraint == "accounts_email_key" {
		return ErrEmailTaken
	}
	return err
}

func (r *postgresRepository) GetAccountByID(ctx context.Context, id string) (*Account, error) {
	row := r.db.QueryRowContext(ctx, "SELECT "+accountColumns+" FROM accounts WHERE id = $1", id)
	var acc Account
	err := row.Scan(&acc.ID, &acc.Name, &acc.Email, &acc.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &acc, nil
}

func (r *postgresRepository) GetCredentialsByEmail(ctx context.Context, email string) (*Account, []byte, error) {
	row := r.db.QueryRowContext(ctx, "SELECT "+accountColumns+", password_hash FROM accounts WHERE email = $1", email)
	var acc Account
	var hash string
	err := row.Scan(&acc.ID, &acc.Name, &acc.Email, &acc.Role, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &acc, []byte(hash), nil
}

func (r *postgresRepository) ListAccounts(ctx context.Context, skip uint64, take uint64) ([]Account, error) {
	rows, err := r.db.QueryContext(
		ctx,
		"SELECT "+accountColumns+" FROM accounts ORDER BY id OFFSET $1 LIMIT $2",
		skip,
		take,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	accounts := []Account{}
	for rows.Next() {
		var acc Account
		if err := rows.Scan(&acc.ID, &acc.Name, &acc.Email, &acc.Role); err != nil {
			return nil, err
		}
		accounts = append(accounts, acc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accounts, nil
}

func (r *postgresRepository) CountAccounts(ctx context.Context) (uint64, error) {
	var total uint64
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM accounts").Scan(&total)
	return total, err
}
