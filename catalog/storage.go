package catalog

import (
	"context"
	"errors"
	"time"
)

// ErrObjectNotFound is returned by Storage when an object does not exist
var ErrObjectNotFound = errors.New("object not found")

// Storage holds the image files. Clients upload them directly with a presigned
// form, so file contents never go through the catalog service.
type Storage interface {
	// PresignUpload returns a form that accepts a single file for key, of exactly
	// contentType and at most maxBytes, until expires has passed
	PresignUpload(ctx context.Context, key string, contentType string, maxBytes int64, expires time.Duration) (*UploadForm, error)
	// Stat returns the size and content type of an object
	Stat(ctx context.Context, key string) (*ObjectInfo, error)
	// ReadPrefix returns the first n bytes of an object (fewer if it is smaller)
	ReadPrefix(ctx context.Context, key string, n int64) ([]byte, error)
	Copy(ctx context.Context, srcKey string, dstKey string) error
	// Delete removes an object; deleting a missing object is not an error
	Delete(ctx context.Context, key string) error
	// PublicURL returns the URL clients download an object from
	PublicURL(key string) string
}

// UploadForm is a presigned POST form: a multipart/form-data POST to URL with
// every field in Fields followed by the file in a field named "file"
type UploadForm struct {
	URL       string
	Fields    map[string]string
	Key       string
	MaxBytes  int64
	ExpiresAt time.Time
}

type ObjectInfo struct {
	Size        int64
	ContentType string
}
