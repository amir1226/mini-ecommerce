package testutil

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"testing"
	"time"
)

// HTTPClient returns an HTTP client for requests a browser would send to S3
// (form uploads, downloads). It trusts the CA bundle in AWS_CA_BUNDLE when set,
// like the AWS SDK does: the AWS Emulator serves HTTPS with its own CA.
func HTTPClient(t *testing.T) *http.Client {
	t.Helper()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if path := os.Getenv("AWS_CA_BUNDLE"); path != "" {
		pem, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading AWS_CA_BUNDLE: %v", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			t.Fatalf("AWS_CA_BUNDLE %s has no certificates", path)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}
}

// RequireS3 skips the test if no S3 server answers at endpoint (fails it if
// REQUIRE_INTEGRATION_DBS is set). Any HTTP response counts as reachable.
func RequireS3(t *testing.T, endpoint string) {
	t.Helper()
	res, err := HTTPClient(t).Get(endpoint)
	if err != nil {
		unreachable(t, "S3 not reachable at %s (start it with docker compose up -d s3): %v", endpoint, err)
	}
	res.Body.Close()
}
