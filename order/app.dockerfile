FROM golang:1.27.3-alpine3.23 AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
COPY vendor ./vendor
# order depends on the account and catalog gRPC clients
COPY account ./account
COPY catalog ./catalog
COPY order ./order

RUN go build -mod=vendor -o /app/bin/order ./order/cmd/order

FROM alpine:3.23

RUN apk add --no-cache ca-certificates

WORKDIR /usr/bin

COPY --from=builder /app/bin/order ./order

EXPOSE 50053

CMD ["./order"]
