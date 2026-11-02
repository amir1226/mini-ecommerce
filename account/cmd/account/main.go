package main

import (
	"context"
	"log"
	"time"

	"github.com/amir1226/mini-ecommerce/account"
	"github.com/avast/retry-go/v5"
	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	DatabaseURL string `envconfig:"DATABASE_URL"`
}

func main() {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		log.Fatalf("Failed to process env: %v", err)
	}

	var r account.Repository
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err := retry.New(
		retry.Attempts(0),
		retry.Delay(2*time.Second),
		retry.Context(ctx),
	).Do(func() error {
		var err error
		r, err = account.NewPostgresRepository(cfg.DatabaseURL)
		return err
	})
	if err != nil {
		log.Fatalf("Failed to create repository: %v", err)
	}
	defer r.Close()
	s := account.NewService(r)
	port := 50051
	log.Printf("Starting gRPC server on port %d...", port)
	log.Fatal(account.ListenGRPC(s, port))
}
