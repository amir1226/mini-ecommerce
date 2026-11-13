CREATE TABLE IF NOT EXISTS orders (
    id          UUID PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL,
    account_id  UUID NOT NULL,
    total_price NUMERIC(12, 2) NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_orders_account_id ON orders (account_id);

CREATE TABLE IF NOT EXISTS order_products (
    order_id   UUID NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    product_id VARCHAR(64) NOT NULL,
    quantity   INT NOT NULL CHECK (quantity > 0),
    PRIMARY KEY (order_id, product_id)
);
