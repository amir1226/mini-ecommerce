package main

import (
	"context"
	"log"
	"time"

	"github.com/amir1226/mini-ecommerce/order"
	"github.com/avast/retry-go/v5"
	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	DatabaseURL string `envconfig:"DATABASE_URL" required:"true"`
	AccountURL  string `envconfig:"ACCOUNT_SERVICE_URL" required:"true"`
	CatalogURL  string `envconfig:"CATALOG_SERVICE_URL" required:"true"`
	Port        int    `envconfig:"PORT" default:"50053"`
}

func main() {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		log.Fatalf("Failed to process env: %v", err)
	}

	var r order.Repository
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err := retry.New(
		retry.Attempts(0),
		retry.Delay(2*time.Second),
		retry.Context(ctx),
		retry.OnRetry(func(attempt uint, err error) {
			log.Printf("Postgres connection failed. Attempt #%d: %v", attempt+1, err)
		}),
	).Do(func() error {
		var err error
		r, err = order.NewPostgresRepository(cfg.DatabaseURL)
		return err
	})
	if err != nil {
		log.Fatalf("Failed to create repository: %v", err)
	}
	defer r.Close()

	s := order.NewService(r)
	log.Printf("Starting gRPC server on port %d...", cfg.Port)
	log.Fatal(order.ListenGRPC(s, cfg.AccountURL, cfg.CatalogURL, cfg.Port))
}
