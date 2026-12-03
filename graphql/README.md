# graphql

Public GraphQL API: the single entry point for clients. It has no storage; every field
is resolved with gRPC calls to [account](../account/), [catalog](../catalog/) and
[order](../order/).

The schema is [`schema.gql`](schema.gql). The code is generated with
[gqlgen](https://gqlgen.com) from it (`go tool gqlgen generate`); resolvers are in
`*_resolver.go`.

## Behavior

- Every call to a service has a 5 second timeout.
- **Errors**: validation, not found and limit errors from the services are shown to the
  client as they are. Anything else is logged and shown as `internal error`, so internal
  details never reach clients.
- **Pagination** (`pagination: { skip, take }`): `take` defaults to 100 and is capped at 100.
  Pages return `items`, `total`, `skip`, `take` and `hasMore`.
- An account's `orders` are only requested to the order service when the query asks for them.

## Examples

For the Playground at `http://localhost:8080/playground`:

```graphql
# Full-text search: accent-insensitive, typo-tolerant ("audifonos", "laptp"), paginated
{
  products(query: "laptop", pagination: { skip: 0, take: 2 }) {
    total
    hasMore
    items { id name price images { url } }
  }
}

# A product by id
{ products(id: "<PRODUCT_ID>") { items { name description price images { key url } } } }

# Accounts with their orders
{
  accounts {
    total
    items { id name orders { createdAt totalPrice products { name price quantity } } }
  }
}

# Create an account and a product
mutation { createAccount(input: { name: "Ana" }) { id } }
mutation { createProduct(input: { name: "Mouse", description: "Inalámbrico", price: 29.99 }) { id } }

# Create an order (totalPrice is computed with catalog prices)
mutation {
  createOrder(input: {
    accountId: "<ACCOUNT_ID>"
    products: [{ id: "<PRODUCT_ID>", quantity: 2 }]
  }) { id totalPrice products { name quantity } }
}
```

Image uploads (`requestProductImageUpload`, `confirmProductImageUpload`,
`removeProductImage`) are explained in [catalog](../catalog/#images).

## Configuration

| Variable              | Description |
|-----------------------|-------------|
| `ACCOUNT_SERVICE_URL` | account gRPC address (required) |
| `CATALOG_SERVICE_URL` | catalog gRPC address (required) |
| `ORDER_SERVICE_URL`   | order gRPC address (required) |
| `PORT`                | HTTP port, default `8080`; the API is at `/graphql` and the Playground at `/playground` |

## Tests

The tests send real GraphQL requests to the gateway, connected to fake account, catalog and
order gRPC servers. They need nothing else running.
