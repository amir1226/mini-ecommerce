# order

Creates orders and lists them by account. Stores them in PostgreSQL, and calls
[account](../account/) and [catalog](../catalog/) when an order is created.

## gRPC API

Defined in [`order.proto`](order.proto):

| RPC                   | Description |
|-----------------------|-------------|
| `PostOrder`           | Creates an order for an account with a list of products and quantities |
| `GetOrdersForAccount` | Lists the orders of an account, with product names and prices |

## Creating an order

1. The request is validated before any call: at least one product, every product with an
   id and a quantity greater than 0. Repeated products are merged, adding their quantities.
2. The account must exist (account service).
3. Names, descriptions and **prices come from the catalog**, never from the client.
   Products the catalog does not know are left out; if none is left, the order is rejected.
4. The total is computed in integer cents, so it has no floating point errors, and must fit
   in `NUMERIC(12,2)` (up to 9,999,999,999.99).
5. The order and its products are stored in one transaction.

| Error | gRPC code |
|-------|-----------|
| Invalid request, no known products, total too large | `InvalidArgument` |
| Account not found | `NotFound` |
| Account or catalog service failing | `Unavailable` |
| Anything else | `Internal`, with a generic message |

`GetOrdersForAccount` returns an empty list for an account without orders, or for an id
that is not a UUID.

## Data

[`up.sql`](up.sql): tables `orders` (id, created_at, account_id, total_price) and
`order_products` (order_id, product_id, quantity). Product names and prices are read from
the catalog when orders are listed.

## Configuration

| Variable              | Description |
|-----------------------|-------------|
| `DATABASE_URL`        | PostgreSQL connection URL (required) |
| `ACCOUNT_SERVICE_URL` | account gRPC address, e.g. `account:50051` (required) |
| `CATALOG_SERVICE_URL` | catalog gRPC address, e.g. `catalog:50052` (required) |
| `PORT`                | gRPC port, default `50053` |

## Tests

Integration tests need PostgreSQL on `127.0.0.1:5434` (`docker compose up -d order_db`),
or the URL in `TEST_ORDER_DATABASE_URL`.
