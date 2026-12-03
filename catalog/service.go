package catalog

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Price limits: prices are handled in cents, and orders store totals as NUMERIC(12,2)
const (
	MinPrice = 0.01
	MaxPrice = 1_000_000_000
)

// Image limits
const (
	MaxImageBytes       = 5 << 20 // 5 MB
	MaxImagesPerProduct = 8
	// How long an upload form is accepted
	UploadExpiry = 10 * time.Minute
)

var (
	ErrInvalidName  = errors.New("product name is required")
	ErrInvalidPrice = errors.New("product price must be between 0.01 and 1000000000")
	// Elasticsearch refuses pages beyond its max_result_window (10000 by default)
	ErrPaginationTooDeep = errors.New("skip + take must not exceed 10000")

	ErrUnsupportedImageType = errors.New("image type must be image/jpeg, image/png or image/webp")
	ErrTooManyImages        = fmt.Errorf("a product can have at most %d images", MaxImagesPerProduct)
	ErrInvalidUploadKey     = errors.New("invalid upload key for this product")
	ErrUploadNotFound       = errors.New("upload not found: it expired, was already confirmed or the file was not sent")
	ErrInvalidImage         = errors.New("the uploaded file is empty, too large or not an image of the requested type")
	ErrImageNotFound        = errors.New("image not found in this product")
)

// imageExtensions maps the accepted content types to the extension of their keys
var imageExtensions = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

// Object keys: files are uploaded to uploads/ and copied to products/ once
// confirmed, so a lifecycle rule on uploads/ removes uploads never confirmed.
//
//	uploads/<product id>/<image id>.<ext>
//	products/<product id>/<image id>.<ext>
const productsPrefix = "products/"

var uploadKeyPattern = regexp.MustCompile(`^uploads/([0-9a-f-]{36})/([0-9a-f-]{36})\.(jpg|png|webp)$`)

type Service interface {
	PostProduct(ctx context.Context, name string, description string, price float64) (*Product, error)
	GetProduct(ctx context.Context, id string) (*Product, error)
	GetProducts(ctx context.Context, skip uint64, take uint64) ([]Product, uint64, error)
	GetProductsWithIDs(ctx context.Context, ids []string) ([]Product, error)
	SearchProducts(ctx context.Context, query string, skip uint64, take uint64) ([]Product, uint64, error)

	// RequestImageUpload returns a form to upload one image of contentType for the product
	RequestImageUpload(ctx context.Context, productID string, contentType string) (*UploadForm, error)
	// ConfirmImageUpload validates the file uploaded with a form and adds it to the product
	ConfirmImageUpload(ctx context.Context, productID string, key string) (*Product, error)
	RemoveProductImage(ctx context.Context, productID string, key string) (*Product, error)
}

type Product struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Price       float64 `json:"price"`
	Images      []Image `json:"images"`
}

type Image struct {
	// Object key in the images bucket
	Key string `json:"key"`
	// Download URL; filled in by the service, not stored
	URL string `json:"url"`
}

type catalogService struct {
	repository Repository
	storage    Storage
}

func NewService(repository Repository, storage Storage) Service {
	return &catalogService{
		repository: repository,
		storage:    storage,
	}
}

func (s *catalogService) PostProduct(ctx context.Context, name string, description string, price float64) (*Product, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidName
	}
	// Written as a negated range so that NaN (which compares false with everything) is rejected too
	if !(price >= MinPrice && price <= MaxPrice) {
		return nil, ErrInvalidPrice
	}

	product := &Product{
		ID:          uuid.Must(uuid.NewV7()).String(),
		Name:        name,
		Description: description,
		Price:       price,
		Images:      []Image{},
	}
	if err := s.repository.PutProduct(ctx, *product); err != nil {
		return nil, err
	}
	return product, nil
}

func (s *catalogService) GetProduct(ctx context.Context, id string) (*Product, error) {
	return s.withURLs(s.repository.GetProductByID(ctx, id))
}

func (s *catalogService) GetProducts(ctx context.Context, skip uint64, take uint64) ([]Product, uint64, error) {
	take = normalizeTake(take)
	if err := checkResultWindow(skip, take); err != nil {
		return nil, 0, err
	}
	products, total, err := s.repository.ListProducts(ctx, skip, take)
	return s.listWithURLs(products), total, err
}

func (s *catalogService) GetProductsWithIDs(ctx context.Context, ids []string) ([]Product, error) {
	products, err := s.repository.ListProductsWithIDs(ctx, ids)
	return s.listWithURLs(products), err
}

func (s *catalogService) SearchProducts(ctx context.Context, query string, skip uint64, take uint64) ([]Product, uint64, error) {
	take = normalizeTake(take)
	if err := checkResultWindow(skip, take); err != nil {
		return nil, 0, err
	}
	products, total, err := s.repository.SearchProducts(ctx, query, skip, take)
	return s.listWithURLs(products), total, err
}

func (s *catalogService) RequestImageUpload(ctx context.Context, productID string, contentType string) (*UploadForm, error) {
	ext, ok := imageExtensions[contentType]
	if !ok {
		return nil, ErrUnsupportedImageType
	}
	product, err := s.getProduct(ctx, productID)
	if err != nil {
		return nil, err
	}
	// Checked again on confirmation: other uploads may be confirmed in between
	if len(product.Images) >= MaxImagesPerProduct {
		return nil, ErrTooManyImages
	}

	key := fmt.Sprintf("%s%s/%s.%s", uploadsPrefix, product.ID, uuid.Must(uuid.NewV7()), ext)
	return s.storage.PresignUpload(ctx, key, contentType, MaxImageBytes, UploadExpiry)
}

// sniffLen is the number of bytes http.DetectContentType looks at
const sniffLen = 512

func (s *catalogService) ConfirmImageUpload(ctx context.Context, productID string, key string) (*Product, error) {
	m := uploadKeyPattern.FindStringSubmatch(key)
	// Only uploads requested for this product can be added to it
	if m == nil || m[1] != productID {
		return nil, ErrInvalidUploadKey
	}
	imageID, ext := m[2], m[3]

	product, err := s.getProduct(ctx, productID)
	if err != nil {
		return nil, err
	}
	if len(product.Images) >= MaxImagesPerProduct {
		s.deleteQuietly(ctx, key)
		return nil, ErrTooManyImages
	}

	// The upload form already limits size and type. The file is checked again
	// because the declared type says nothing about the contents, and the key
	// could have been written by other means.
	info, err := s.storage.Stat(ctx, key)
	if errors.Is(err, ErrObjectNotFound) {
		return nil, ErrUploadNotFound
	}
	if err != nil {
		return nil, err
	}
	wantType := contentTypeFor(ext)
	if info.Size <= 0 || info.Size > MaxImageBytes || info.ContentType != wantType {
		s.deleteQuietly(ctx, key)
		return nil, ErrInvalidImage
	}
	head, err := s.storage.ReadPrefix(ctx, key, sniffLen)
	if errors.Is(err, ErrObjectNotFound) {
		return nil, ErrUploadNotFound
	}
	if err != nil {
		return nil, err
	}
	if http.DetectContentType(head) != wantType {
		s.deleteQuietly(ctx, key)
		return nil, ErrInvalidImage
	}

	imageKey := fmt.Sprintf("%s%s/%s.%s", productsPrefix, productID, imageID, ext)
	if err := s.storage.Copy(ctx, key, imageKey); err != nil {
		if errors.Is(err, ErrObjectNotFound) {
			return nil, ErrUploadNotFound
		}
		return nil, err
	}
	// The repository enforces the limit atomically, in case several uploads of
	// the same product are confirmed at the same time
	updated, err := s.repository.AddProductImage(ctx, productID, imageKey, MaxImagesPerProduct)
	if err != nil {
		s.deleteQuietly(ctx, imageKey)
		if errors.Is(err, ErrTooManyImages) {
			s.deleteQuietly(ctx, key)
		}
		return nil, err
	}
	// If this fails, the lifecycle rule on uploads/ removes the file later
	s.deleteQuietly(ctx, key)
	return s.withURLs(updated, nil)
}

func (s *catalogService) RemoveProductImage(ctx context.Context, productID string, key string) (*Product, error) {
	if !isCanonicalUUID(productID) {
		return nil, ErrNotFound
	}
	// Only keys stored in the product are removed: any other key fails here
	// with ErrImageNotFound, before anything is deleted from the bucket
	updated, err := s.repository.RemoveProductImage(ctx, productID, key)
	if err != nil {
		return nil, err
	}
	// The product no longer references the file; failing to delete it only
	// leaves an orphan file, which is not worth failing the request for
	s.deleteQuietly(ctx, key)
	return s.withURLs(updated, nil)
}

// getProduct returns the product, or ErrNotFound for ids that are not UUIDs:
// they cannot belong to this service, and ids are used in object keys
func (s *catalogService) getProduct(ctx context.Context, id string) (*Product, error) {
	if !isCanonicalUUID(id) {
		return nil, ErrNotFound
	}
	return s.repository.GetProductByID(ctx, id)
}

// isCanonicalUUID accepts UUIDs in the lowercase hyphenated form the service creates
func isCanonicalUUID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

func (s *catalogService) deleteQuietly(ctx context.Context, key string) {
	if err := s.storage.Delete(ctx, key); err != nil {
		log.Printf("Error deleting object %s: %v", key, err)
	}
}

func contentTypeFor(ext string) string {
	for ct, e := range imageExtensions {
		if e == ext {
			return ct
		}
	}
	return ""
}

// withURLs fills in the download URL of each image of a product
func (s *catalogService) withURLs(p *Product, err error) (*Product, error) {
	if err != nil || p == nil {
		return p, err
	}
	if p.Images == nil {
		p.Images = []Image{}
	}
	for i := range p.Images {
		p.Images[i].URL = s.storage.PublicURL(p.Images[i].Key)
	}
	return p, nil
}

func (s *catalogService) listWithURLs(products []Product) []Product {
	for i := range products {
		s.withURLs(&products[i], nil)
	}
	return products
}

// normalizeTake enforces a default and maximum page size of 100
func normalizeTake(take uint64) uint64 {
	if take == 0 || take > 100 {
		return 100
	}
	return take
}

// maxResultWindow matches Elasticsearch's default index.max_result_window
const maxResultWindow = 10000

func checkResultWindow(skip uint64, take uint64) error {
	// Written as a subtraction so that a huge skip cannot overflow skip + take
	if skip > maxResultWindow-take {
		return ErrPaginationTooDeep
	}
	return nil
}
