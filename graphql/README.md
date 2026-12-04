# graphql

Public GraphQL API: the single entry point for clients. It has no storage; every field
is resolved with gRPC calls to [account](../account/), [catalog](../catalog/) and
[order](../order/).

The schema is [`schema.gql`](schema.gql). The code is generated with
[gqlgen](https://gqlgen.com) from it (`go tool gqlgen generate`); resolvers are in
`*_resolver.go`.

## Authentication

`register` and `login` return a token. Requests send it in a header:

```
Authorization: Bearer <token>
```

The gateway verifies it on every request (signature and expiration, with `JWT_SECRET`,
the same secret the [account](../account/#tokens) service signs with) and takes the account
and its role from it. A request without a valid token still works for public operations.

| Who | Operations |
|-----|------------|
| Anyone | `products`, `register`, `login` |
| Logged in | `me`, `createOrder` (always for the account of the token) |
| Admin | `accounts`, `createProduct`, `requestProductImageUpload`, `confirmProductImageUpload`, `removeProductImage` |

Errors: `authentication required` (no token), `invalid or expired token`, and
`admin role required`.

## Behavior

- Every call to a service has a 5 second timeout.
- **Errors**: validation, not found, limit, taken email and wrong password errors from the
  services are shown to the client as they are. Anything else is logged and shown as `internal error`, so internal
  details never reach clients.
- **Pagination** (`pagination: { skip, take }`): `take` defaults to 100 and is capped at 100.
  Pages return `items`, `total`, `skip`, `take` and `hasMore`.
- An account's `orders` are only requested to the order service when the query asks for them.

## Examples

For the Playground at `http://localhost:8080/playground`. The sample accounts of the seed
are listed in [scripts/seed](../scripts/seed/main.go): `ana@example.com` / `password123`, and
the admin `admin@example.com` / `admin-password`.

```graphql
# Log in (or register) and copy the token into the HTTP HEADERS tab of the Playground:
# { "Authorization": "Bearer <TOKEN>" }
mutation {
  login(input: { email: "ana@example.com", password: "password123" }) {
    token expiresAt account { id name role }
  }
}
mutation {
  register(input: { name: "Bob", email: "bob@example.com", password: "a long password" }) { token }
}

# The logged in account with its orders
{ me { name email orders { createdAt totalPrice products { name price quantity } } } }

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

# Create an order for the logged in account (totalPrice is computed with catalog prices)
mutation {
  createOrder(input: { products: [{ id: "<PRODUCT_ID>", quantity: 2 }] }) {
    id totalPrice products { name quantity }
  }
}

# As admin: every account with its orders, and a new product
{ accounts { total items { id name email role orders { totalPrice } } } }
mutation { createProduct(input: { name: "Mouse", description: "Inalámbrico", price: 29.99 }) { id } }
```

Image uploads (`requestProductImageUpload`, `confirmProductImageUpload`,
`removeProductImage`) are explained in [catalog](../catalog/#images).

## Configuration

| Variable              | Description |
|-----------------------|-------------|
| `ACCOUNT_SERVICE_URL` | account gRPC address (required) |
| `CATALOG_SERVICE_URL` | catalog gRPC address (required) |
| `ORDER_SERVICE_URL`   | order gRPC address (required) |
| `JWT_SECRET`          | Secret that verifies the tokens, the same as the account service's (required) |
| `PORT`                | HTTP port, default `8080`; the API is at `/graphql` and the Playground at `/playground` |

## Tests

The tests send real GraphQL requests to the gateway, connected to fake account, catalog and
order gRPC servers, with real tokens signed with a test secret. They need nothing else running.
