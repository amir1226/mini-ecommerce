//go:build integration

package catalog

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/amir1226/mini-ecommerce/internal/testutil"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Integration tests against a real S3 API: the AWS Emulator from docker-compose
// (through its HTTP proxy) by default. Override it with TEST_S3_ENDPOINT, and
// AWS_CA_BUNDLE for an HTTPS endpoint with its own CA (as CI does).
//
// Each test uses its own bucket, deleted at the end.
const (
	defaultTestS3Endpoint = "http://127.0.0.1:9000"
	testOrigin            = "http://localhost:5173"
)

func s3Endpoint() string {
	return testutil.Env("TEST_S3_ENDPOINT", defaultTestS3Endpoint)
}

func newTestStorage(t *testing.T) *S3Storage {
	t.Helper()
	endpoint := s3Endpoint()
	testutil.RequireS3(t, endpoint)
	// The emulator accepts any credentials; real ones from the environment are kept
	if os.Getenv("AWS_ACCESS_KEY_ID") == "" {
		t.Setenv("AWS_ACCESS_KEY_ID", "test")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	}

	ctx := context.Background()
	bucket := "test-images-" + testutil.RandomSuffix(t)
	storage, err := NewS3Storage(ctx, S3Config{Bucket: bucket, Endpoint: endpoint, CORSOrigins: []string{testOrigin}})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.EnsureBucket(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { deleteBucket(t, storage) })
	return storage
}

func deleteBucket(t *testing.T, s *S3Storage) {
	ctx := context.Background()
	list, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &s.bucket})
	if err != nil {
		t.Errorf("listing bucket %s: %v", s.bucket, err)
		return
	}
	for _, obj := range list.Contents {
		if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: obj.Key}); err != nil {
			t.Errorf("deleting %s: %v", aws.ToString(obj.Key), err)
		}
	}
	if _, err := s.client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &s.bucket}); err != nil {
		t.Errorf("deleting bucket %s: %v", s.bucket, err)
	}
}

// postForm uploads data the way a browser submits the form; overrides replace field values
func postForm(t *testing.T, form *UploadForm, data []byte, overrides map[string]string) (int, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, value := range form.Fields {
		if v, ok := overrides[name]; ok {
			value = v
		}
		w.WriteField(name, value)
	}
	// S3 ignores fields after the file
	fw, err := w.CreateFormFile("file", "image")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(data)
	w.Close()

	req, err := http.NewRequest(http.MethodPost, form.URL, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := testutil.HTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestS3EnsureBucketIsIdempotent(t *testing.T) {
	s := newTestStorage(t)
	if err := s.EnsureBucket(context.Background()); err != nil {
		t.Fatalf("second EnsureBucket: %v", err)
	}
}

func TestS3UploadFormAndObjectOperations(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	data := encodePNG(t)

	form, err := s.PresignUpload(ctx, "uploads/p/i.png", "image/png", 1024, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := postForm(t, form, data, nil); code/100 != 2 {
		t.Fatalf("upload: HTTP %d %s", code, body)
	}

	info, err := s.Stat(ctx, "uploads/p/i.png")
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != int64(len(data)) || info.ContentType != "image/png" {
		t.Errorf("stat = %+v, want %d bytes of image/png", info, len(data))
	}

	head, err := s.ReadPrefix(ctx, "uploads/p/i.png", 8)
	if err != nil || !bytes.Equal(head, data[:8]) {
		t.Errorf("ReadPrefix(8) = %v, %v; want the first 8 bytes", head, err)
	}
	all, err := s.ReadPrefix(ctx, "uploads/p/i.png", 1<<20)
	if err != nil || !bytes.Equal(all, data) {
		t.Errorf("ReadPrefix beyond the size returned %d bytes, %v; want the whole file", len(all), err)
	}

	if err := s.Copy(ctx, "uploads/p/i.png", "products/p/i.png"); err != nil {
		t.Fatal(err)
	}
	if info, err := s.Stat(ctx, "products/p/i.png"); err != nil || info.ContentType != "image/png" {
		t.Errorf("copy: stat = %+v, %v; the content type must be kept", info, err)
	}

	if err := s.Delete(ctx, "uploads/p/i.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stat(ctx, "uploads/p/i.png"); !errors.Is(err, ErrObjectNotFound) {
		t.Errorf("stat after delete: %v, want ErrObjectNotFound", err)
	}
}

// These checks are why the AWS Emulator is used instead of a permissive mock:
// the upload limits are enforced by S3 itself, through the form policy
func TestS3UploadFormPolicy(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	const max = 1024

	tests := []struct {
		name      string
		data      []byte
		overrides map[string]string
		wantCode  int
		wantError string
	}{
		{"exactly the maximum size", bytes.Repeat([]byte{1}, max), nil, 204, ""},
		{"one byte over the maximum", bytes.Repeat([]byte{1}, max+1), nil, 400, "EntityTooLarge"},
		{"empty file", nil, nil, 400, "EntityTooSmall"},
		{"another content type", []byte("<html>"), map[string]string{"Content-Type": "text/html"}, 403, "AccessDenied"},
		{"another key", []byte{1}, map[string]string{"key": "products/p/forged.png"}, 403, "AccessDenied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form, err := s.PresignUpload(ctx, "uploads/p/"+testutil.RandomSuffix(t)+".png", "image/png", max, time.Minute)
			if err != nil {
				t.Fatal(err)
			}

			code, body := postForm(t, form, tt.data, tt.overrides)

			if code != tt.wantCode || !strings.Contains(body, tt.wantError) {
				t.Fatalf("HTTP %d %s, want %d %s", code, body, tt.wantCode, tt.wantError)
			}
			if tt.wantCode/100 != 2 {
				if _, err := s.Stat(ctx, form.Key); !errors.Is(err, ErrObjectNotFound) {
					t.Errorf("rejected upload was stored (stat: %v)", err)
				}
			}
		})
	}
}

func TestS3PublicURLServesConfirmedImages(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	data := encodePNG(t)
	form, err := s.PresignUpload(ctx, "uploads/p/i.png", "image/png", 1024, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := postForm(t, form, data, nil); code/100 != 2 {
		t.Fatalf("upload: HTTP %d %s", code, body)
	}
	if err := s.Copy(ctx, "uploads/p/i.png", "products/p/i.png"); err != nil {
		t.Fatal(err)
	}

	// Without credentials, as a browser <img> does
	res, err := testutil.HTTPClient(t).Get(s.PublicURL("products/p/i.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !bytes.Equal(got, data) || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("GET %s: HTTP %d, %s, %d bytes", s.PublicURL("products/p/i.png"), res.StatusCode, res.Header.Get("Content-Type"), len(got))
	}
}

func TestS3CORS(t *testing.T) {
	s := newTestStorage(t)
	preflight := func(origin string) string {
		req, _ := http.NewRequest(http.MethodOptions, s.PublicURL(""), nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		res, err := testutil.HTTPClient(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.Header.Get("Access-Control-Allow-Origin")
	}

	if got := preflight(testOrigin); got != testOrigin {
		t.Errorf("allowed origin: Access-Control-Allow-Origin = %q", got)
	}
	if got := preflight("http://evil.example"); got != "" {
		t.Errorf("other origin: Access-Control-Allow-Origin = %q, want none", got)
	}
}

func TestS3MissingObjects(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	if _, err := s.Stat(ctx, "uploads/missing.png"); !errors.Is(err, ErrObjectNotFound) {
		t.Errorf("Stat: %v, want ErrObjectNotFound", err)
	}
	if _, err := s.ReadPrefix(ctx, "uploads/missing.png", 512); !errors.Is(err, ErrObjectNotFound) {
		t.Errorf("ReadPrefix: %v, want ErrObjectNotFound", err)
	}
	if err := s.Copy(ctx, "uploads/missing.png", "products/x.png"); !errors.Is(err, ErrObjectNotFound) {
		t.Errorf("Copy: %v, want ErrObjectNotFound", err)
	}
	if err := s.Delete(ctx, "uploads/missing.png"); err != nil {
		t.Errorf("Delete: %v, want no error", err)
	}
}

func TestS3ReadPrefixOfEmptyObject(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: aws.String("empty"), Body: bytes.NewReader(nil)}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.ReadPrefix(ctx, "empty", 512); err != nil || len(b) != 0 {
		t.Fatalf("got %v, %v; want no bytes", b, err)
	}
}

func TestNewS3StorageRequiresBucket(t *testing.T) {
	if _, err := NewS3Storage(context.Background(), S3Config{}); err == nil {
		t.Fatal("want error")
	}
}

func TestPublicURLs(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		cfg  S3Config
		want string
	}{
		{S3Config{Bucket: "b", Region: "eu-west-1"}, "https://b.s3.eu-west-1.amazonaws.com/products/p/i.png"},
		{S3Config{Bucket: "b", Endpoint: "http://s3:9000"}, "http://s3:9000/b/products/p/i.png"},
		{S3Config{Bucket: "b", Endpoint: "http://s3:9000", PublicEndpoint: "http://localhost:9000/"}, "http://localhost:9000/b/products/p/i.png"},
		{S3Config{Bucket: "b", PublicBaseURL: "https://cdn.example/"}, "https://cdn.example/products/p/i.png"},
	}
	for _, tt := range tests {
		s, err := NewS3Storage(ctx, tt.cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.PublicURL("products/p/i.png"); got != tt.want {
			t.Errorf("%+v: got %s, want %s", tt.cfg, got, tt.want)
		}
	}
}

// After an S3 emulator restart the bucket is gone; with CreateBucket the next
// upload form recreates it, fully configured
func TestS3BucketIsRecreatedForUploads(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	deleteBucket(t, s)
	s.createBucket = true

	form, err := s.PresignUpload(ctx, "uploads/p/i.png", "image/png", 1024, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := postForm(t, form, encodePNG(t), nil); code/100 != 2 {
		t.Fatalf("upload after recreating the bucket: HTTP %d %s", code, body)
	}
	if _, err := s.client.GetBucketCors(ctx, &s3.GetBucketCorsInput{Bucket: &s.bucket}); err != nil {
		t.Errorf("recreated bucket has no CORS: %v", err)
	}
}

func TestS3MissingBucketIsNotCreatedByDefault(t *testing.T) {
	s := newTestStorage(t)
	deleteBucket(t, s)
	t.Cleanup(func() {
		// deleteBucket runs again at cleanup: recreate it so that it succeeds
		s.EnsureBucket(context.Background())
	})

	if _, err := s.PresignUpload(context.Background(), "uploads/p/i.png", "image/png", 1024, time.Minute); err != nil {
		t.Fatalf("presigning makes no calls without CreateBucket: %v", err)
	}
	if _, err := s.client.HeadBucket(context.Background(), &s3.HeadBucketInput{Bucket: &s.bucket}); err == nil {
		t.Fatal("the bucket must not be created without CreateBucket")
	}
}
