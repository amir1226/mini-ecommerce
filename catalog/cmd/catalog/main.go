package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/amir1226/mini-ecommerce/catalog"
	"github.com/avast/retry-go/v5"
	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	ElasticsearchURL string `envconfig:"ELASTICSEARCH_URL" required:"true"`
	Port             int    `envconfig:"PORT" default:"50052"`
}

func main() {
	fmt.Println("Starting catalog service...")
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		log.Fatalf("Failed to process env: %v", err)
	}

	var r catalog.Repository
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err := retry.New(
		retry.Attempts(0),
		retry.Delay(2*time.Second),
		retry.Context(ctx),
		retry.OnRetry(func(attempt uint, err error) {
			log.Printf(
				"Elasticsearch connection failed. Attempt #%d: %v",
				attempt+1,
				err,
			)
		}),
	).Do(func() error {
		var err error
		r, err = catalog.NewElasticSearchRepository(ctx, cfg.ElasticsearchURL)
		return err
	})
	if err != nil {
		log.Fatalf("Failed to create repository: %v", err)
	}
	defer r.Close()
	s := catalog.NewService(r)
	log.Printf("Starting gRPC server on port %d...", cfg.Port)
	log.Fatal(catalog.ListenGRPC(s, cfg.Port))
}
