FROM golang:1.27.3-alpine3.23 AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
# The gateway uses the gRPC clients of every microservice
COPY account ./account
COPY catalog ./catalog
COPY order ./order
COPY graphql ./graphql

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -o /app/bin/graphql ./graphql

FROM alpine:3.23

RUN apk add --no-cache ca-certificates

WORKDIR /usr/bin

COPY --from=builder /app/bin/graphql ./graphql

EXPOSE 8080

CMD ["./graphql"]
