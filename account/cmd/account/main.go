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
	DatabaseURL string `envconfig:"DATABASE_URL" required:"true"`
	Port        int    `envconfig:"PORT" default:"50051"`
	// Secret that signs the tokens; the gateway verifies them with the same one
	JWTSecret string        `envconfig:"JWT_SECRET" required:"true"`
	TokenTTL  time.Duration `envconfig:"TOKEN_TTL" default:"24h"`
	// Accounts registered with these emails (comma separated) are admins
	AdminEmails []string `envconfig:"ADMIN_EMAILS"`
}

func main() {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		log.Fatalf("Failed to process env: %v", err)
	}
	tokens, err := account.NewTokens(cfg.JWTSecret, cfg.TokenTTL)
	if err != nil {
		log.Fatalf("JWT_SECRET: %v", err)
	}

	var r account.Repository
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err = retry.New(
		retry.Attempts(0),
		retry.Delay(2*time.Second),
		retry.Context(ctx),
		retry.OnRetry(func(attempt uint, err error) {
			log.Printf("Postgres connection failed. Attempt #%d: %v", attempt+1, err)
		}),
	).Do(func() error {
		var err error
		r, err = account.NewPostgresRepository(cfg.DatabaseURL)
		return err
	})
	if err != nil {
		log.Fatalf("Failed to create repository: %v", err)
	}
	defer r.Close()

	s := account.NewService(r, tokens, cfg.AdminEmails)
	log.Printf("Starting gRPC server on port %d...", cfg.Port)
	log.Fatal(account.ListenGRPC(s, cfg.Port))
}
