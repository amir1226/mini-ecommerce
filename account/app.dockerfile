FROM golang:1.27.3-alpine3.23 AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
COPY vendor ./vendor
COPY account ./account

RUN go build -mod=vendor -o /app/bin/account ./account/cmd

FROM alpine:3.23

RUN apk add --no-cache ca-certificates

WORKDIR /usr/bin

COPY --from=builder /app/bin/account ./account

EXPOSE 50051

CMD ["./account"]