package main

import (
	"fmt"
	"log"
	"net/http"

	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/amir1226/mini-ecommerce/account"
	"github.com/kelseyhightower/envconfig"
)

type AppConfig struct {
	AccountURL string `envconfig:"ACCOUNT_SERVICE_URL" required:"true"`
	CatalogURL string `envconfig:"CATALOG_SERVICE_URL" required:"true"`
	OrderURL   string `envconfig:"ORDER_SERVICE_URL" required:"true"`
	Port       int    `envconfig:"PORT" default:"8080"`
	// Same secret as the account service, which signs the tokens
	JWTSecret string `envconfig:"JWT_SECRET" required:"true"`
}

func main() {
	var cfg AppConfig
	err := envconfig.Process("", &cfg)
	if err != nil {
		log.Fatalf("Failed to process environment variables: %v", err)
	}

	// The gateway only verifies tokens, so their lifetime does not matter here
	tokens, err := account.NewTokens(cfg.JWTSecret, 0)
	if err != nil {
		log.Fatalf("JWT_SECRET: %v", err)
	}

	s, err := NewGraphQLServer(cfg.AccountURL, cfg.CatalogURL, cfg.OrderURL, tokens)
	if err != nil {
		log.Fatalf("Failed to create GraphQL server: %v", err)
	}
	defer s.Close()

	http.Handle("/graphql", s.Handler())
	http.Handle("/playground", playground.Handler("GraphQL Playground", "/graphql"))

	log.Printf("Starting GraphQL server on port %d (playground at /playground)...", cfg.Port)
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%d", cfg.Port), nil))
}
