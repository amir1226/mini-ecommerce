package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3Config configures the image storage. Credentials come from the standard AWS
// sources (environment variables, shared files, the ECS task role...).
type S3Config struct {
	Bucket string
	Region string
	// Endpoint overrides the S3 endpoint the service talks to (local emulator);
	// empty means AWS
	Endpoint string
	// PublicEndpoint is the endpoint clients reach, used to presign upload forms.
	// It differs from Endpoint when the service and the browser reach S3 through
	// different hosts (http://s3:9000 inside Docker, http://localhost:9000 outside).
	// Empty means Endpoint.
	PublicEndpoint string
	// PublicBaseURL is the URL images are downloaded from, followed by the object
	// key (a CDN in front of the bucket, for example). Empty means the bucket URL.
	PublicBaseURL string
	// CreateBucket makes the storage create and configure the bucket whenever it
	// is missing (see EnsureBucket). Local development only: the S3 emulator
	// loses its buckets when it restarts. In AWS the bucket is managed by the
	// infrastructure code.
	CreateBucket bool
	// CORSOrigins are the origins allowed to upload when the bucket is created
	CORSOrigins []string
}

type S3Storage struct {
	client       *s3.Client
	presign      *s3.PresignClient
	bucket       string
	region       string
	publicBase   string
	createBucket bool
	corsOrigins  []string
}

var _ Storage = (*S3Storage)(nil)

func NewS3Storage(ctx context.Context, cfg S3Config) (*S3Storage, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("S3 bucket is required")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	awsCfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(cfg.Region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS configuration: %w", err)
	}

	clientFor := func(endpoint string) *s3.Client {
		return s3.NewFromConfig(awsCfg, func(o *s3.Options) {
			if endpoint != "" {
				o.BaseEndpoint = aws.String(endpoint)
				// Emulators only support bucket names in the path
				o.UsePathStyle = true
			}
		})
	}

	publicEndpoint := cfg.PublicEndpoint
	if publicEndpoint == "" {
		publicEndpoint = cfg.Endpoint
	}
	publicBase := strings.TrimRight(cfg.PublicBaseURL, "/")
	if publicBase == "" {
		if publicEndpoint != "" {
			publicBase = strings.TrimRight(publicEndpoint, "/") + "/" + cfg.Bucket
		} else {
			publicBase = fmt.Sprintf("https://%s.s3.%s.amazonaws.com", cfg.Bucket, cfg.Region)
		}
	}

	return &S3Storage{
		client:       clientFor(cfg.Endpoint),
		presign:      s3.NewPresignClient(clientFor(publicEndpoint)),
		bucket:       cfg.Bucket,
		region:       cfg.Region,
		publicBase:   publicBase,
		createBucket: cfg.CreateBucket,
		corsOrigins:  cfg.CORSOrigins,
	}, nil
}

// uploadsPrefix holds files that were uploaded but not confirmed yet
const uploadsPrefix = "uploads/"

// EnsureBucket creates and configures the bucket for local development and tests.
// In AWS the bucket is managed by the infrastructure code instead.
//   - CORS: browsers on corsOrigins can upload (POST) and download (GET)
//   - lifecycle: uploads that were never confirmed are deleted after a day
//   - policy: anyone can download confirmed images (products/ prefix)
func (s *S3Storage) EnsureBucket(ctx context.Context) error {
	corsOrigins := s.corsOrigins
	input := &s3.CreateBucketInput{Bucket: &s.bucket}
	if s.region != "us-east-1" {
		input.CreateBucketConfiguration = &types.CreateBucketConfiguration{
			LocationConstraint: types.BucketLocationConstraint(s.region),
		}
	}
	if _, err := s.client.CreateBucket(ctx, input); err != nil && !hasErrorCode(err, "BucketAlreadyOwnedByYou") {
		return fmt.Errorf("creating bucket %s: %w", s.bucket, err)
	}

	if len(corsOrigins) > 0 {
		_, err := s.client.PutBucketCors(ctx, &s3.PutBucketCorsInput{
			Bucket: &s.bucket,
			CORSConfiguration: &types.CORSConfiguration{CORSRules: []types.CORSRule{{
				AllowedOrigins: corsOrigins,
				AllowedMethods: []string{"GET", "POST"},
				AllowedHeaders: []string{"*"},
				MaxAgeSeconds:  aws.Int32(3600),
			}}},
		})
		if err != nil {
			return fmt.Errorf("configuring CORS of bucket %s: %w", s.bucket, err)
		}
	}

	_, err := s.client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
		Bucket: &s.bucket,
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: []types.LifecycleRule{{
			ID:                             aws.String("expire-unconfirmed-uploads"),
			Status:                         types.ExpirationStatusEnabled,
			Filter:                         &types.LifecycleRuleFilter{Prefix: aws.String(uploadsPrefix)},
			Expiration:                     &types.LifecycleExpiration{Days: aws.Int32(1)},
			AbortIncompleteMultipartUpload: &types.AbortIncompleteMultipartUpload{DaysAfterInitiation: aws.Int32(1)},
		}}},
	})
	if err != nil {
		return fmt.Errorf("configuring lifecycle of bucket %s: %w", s.bucket, err)
	}

	// New buckets block public policies (S3 Block Public Access); public ACLs stay blocked
	_, err = s.client.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{
		Bucket: &s.bucket,
		PublicAccessBlockConfiguration: &types.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(true),
			BlockPublicPolicy:     aws.Bool(false),
			RestrictPublicBuckets: aws.Bool(false),
		},
	})
	if err != nil {
		return fmt.Errorf("configuring public access of bucket %s: %w", s.bucket, err)
	}

	policy, err := json.Marshal(map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Sid":       "PublicReadProductImages",
			"Effect":    "Allow",
			"Principal": "*",
			"Action":    "s3:GetObject",
			"Resource":  "arn:aws:s3:::" + s.bucket + "/" + productsPrefix + "*",
		}},
	})
	if err != nil {
		return err
	}
	if _, err := s.client.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{Bucket: &s.bucket, Policy: aws.String(string(policy))}); err != nil {
		return fmt.Errorf("configuring policy of bucket %s: %w", s.bucket, err)
	}
	return nil
}

// ensureBucketExists recreates the bucket if it is missing, when CreateBucket is set
func (s *S3Storage) ensureBucketExists(ctx context.Context) error {
	if !s.createBucket {
		return nil
	}
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket})
	if err == nil {
		return nil
	}
	if !errors.Is(notFoundAs(err, ErrObjectNotFound), ErrObjectNotFound) && !hasErrorCode(err, "NoSuchBucket") {
		return err
	}
	log.Printf("Bucket %s is missing (did the S3 emulator restart?): creating it", s.bucket)
	return s.EnsureBucket(ctx)
}

func (s *S3Storage) PresignUpload(ctx context.Context, key string, contentType string, maxBytes int64, expires time.Duration) (*UploadForm, error) {
	// An upload is the first write after an emulator restart, so the bucket is checked here
	if err := s.ensureBucketExists(ctx); err != nil {
		return nil, err
	}
	req, err := s.presign.PresignPostObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key}, func(o *s3.PresignPostOptions) {
		o.Expires = expires
		o.Conditions = []any{
			[]any{"content-length-range", 1, maxBytes},
			[]any{"eq", "$Content-Type", contentType},
		}
	})
	if err != nil {
		return nil, err
	}
	fields := make(map[string]string, len(req.Values)+1)
	for k, v := range req.Values {
		fields[k] = v
	}
	// The policy requires this exact value, so the form includes it
	fields["Content-Type"] = contentType
	return &UploadForm{
		URL:       req.URL,
		Fields:    fields,
		Key:       key,
		MaxBytes:  maxBytes,
		ExpiresAt: time.Now().Add(expires),
	}, nil
}

func (s *S3Storage) Stat(ctx context.Context, key string) (*ObjectInfo, error) {
	res, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return nil, notFoundAs(err, ErrObjectNotFound)
	}
	return &ObjectInfo{Size: aws.ToInt64(res.ContentLength), ContentType: aws.ToString(res.ContentType)}, nil
}

func (s *S3Storage) ReadPrefix(ctx context.Context, key string, n int64) ([]byte, error) {
	if n <= 0 {
		return []byte{}, nil
	}
	res, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    &key,
		Range:  aws.String(fmt.Sprintf("bytes=0-%d", n-1)),
	})
	if err != nil {
		// A range cannot be satisfied by an empty object
		if hasErrorCode(err, "InvalidRange") {
			return []byte{}, nil
		}
		return nil, notFoundAs(err, ErrObjectNotFound)
	}
	defer res.Body.Close()
	// Limit the read in case the server ignores the range
	return io.ReadAll(io.LimitReader(res.Body, n))
}

func (s *S3Storage) Copy(ctx context.Context, srcKey string, dstKey string) error {
	_, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     &s.bucket,
		Key:        &dstKey,
		CopySource: aws.String(s.bucket + "/" + escapeKey(srcKey)),
	})
	return notFoundAs(err, ErrObjectNotFound)
}

func (s *S3Storage) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	return err
}

func (s *S3Storage) PublicURL(key string) string {
	return s.publicBase + "/" + escapeKey(key)
}

// escapeKey URL-encodes each segment of an object key, keeping the slashes
func escapeKey(key string) string {
	segments := strings.Split(key, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

func hasErrorCode(err error, codes ...string) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, c := range codes {
		if apiErr.ErrorCode() == c {
			return true
		}
	}
	return false
}

// notFoundAs replaces S3 "not found" errors with target
func notFoundAs(err error, target error) error {
	if err == nil {
		return nil
	}
	if hasErrorCode(err, "NotFound", "NoSuchKey") {
		return target
	}
	// HEAD responses have no body, so the error code may be missing: use the status
	var httpErr interface{ HTTPStatusCode() int }
	if errors.As(err, &httpErr) && httpErr.HTTPStatusCode() == 404 {
		return target
	}
	return err
}
