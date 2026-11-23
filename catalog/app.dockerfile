FROM golang:1.27.3-alpine3.23 AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY catalog ./catalog

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -o /app/bin/catalog ./catalog/cmd/catalog

FROM alpine:3.23

RUN apk add --no-cache ca-certificates

WORKDIR /usr/bin

COPY --from=builder /app/bin/catalog ./catalog

EXPOSE 50052

CMD ["./catalog"]