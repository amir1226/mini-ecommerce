# Sample data loader, run once by docker compose on startup (see the seed service).
# Not named app.dockerfile: it is not a service, so CI does not build it.
FROM golang:1.27.3-alpine3.23 AS builder

WORKDIR /app

COPY go.mod go.sum ./
COPY scripts/seed ./scripts/seed

# Standard library only: no module download needed
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -o /app/bin/seed ./scripts/seed

FROM alpine:3.23

COPY --from=builder /app/bin/seed /usr/bin/seed

ENTRYPOINT ["seed"]
