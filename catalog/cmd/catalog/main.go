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

	// Product images; AWS credentials come from the standard AWS sources
	S3Bucket         string `envconfig:"S3_BUCKET" required:"true"`
	S3Region         string `envconfig:"S3_REGION" default:"us-east-1"`
	S3Endpoint       string `envconfig:"S3_ENDPOINT"`
	S3PublicEndpoint string `envconfig:"S3_PUBLIC_ENDPOINT"`
	ImagesBaseURL    string `envconfig:"IMAGES_BASE_URL"`
	// Local development only: create and configure the bucket on startup, and
	// again whenever it goes missing (the S3 emulator loses it on restart)
	S3CreateBucket bool     `envconfig:"S3_CREATE_BUCKET" default:"false"`
	S3CORSOrigins  []string `envconfig:"S3_CORS_ORIGINS"`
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

	storage, err := catalog.NewS3Storage(ctx, catalog.S3Config{
		Bucket:         cfg.S3Bucket,
		Region:         cfg.S3Region,
		Endpoint:       cfg.S3Endpoint,
		PublicEndpoint: cfg.S3PublicEndpoint,
		PublicBaseURL:  cfg.ImagesBaseURL,
		CreateBucket:   cfg.S3CreateBucket,
		CORSOrigins:    cfg.S3CORSOrigins,
	})
	if err != nil {
		log.Fatalf("Failed to create image storage: %v", err)
	}
	if cfg.S3CreateBucket {
		if err := storage.EnsureBucket(ctx); err != nil {
			log.Fatalf("Failed to set up bucket: %v", err)
		}
		log.Printf("Bucket %s is ready", cfg.S3Bucket)
	}

	s := catalog.NewService(r, storage)
	log.Printf("Starting gRPC server on port %d...", cfg.Port)
	log.Fatal(catalog.ListenGRPC(s, cfg.Port))
}
