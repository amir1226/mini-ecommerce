FROM golang:1.27.3-alpine3.23 AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
COPY vendor ./vendor
COPY catalog ./catalog

RUN go build -mod=vendor -o /app/bin/catalog ./catalog/cmd

FROM alpine:3.23

RUN apk add --no-cache ca-certificates

WORKDIR /usr/bin

COPY --from=builder /app/bin/catalog ./catalog

EXPOSE 50052

CMD ["./catalog"]