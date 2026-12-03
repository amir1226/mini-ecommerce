package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// --- Fakes ---

func (r *fakeRepository) AddProductImage(ctx context.Context, id string, key string, max int) (*Product, error) {
	if r.addErr != nil {
		return nil, r.addErr
	}
	p, ok := r.products[id]
	if !ok {
		return nil, ErrNotFound
	}
	if !hasImage(&p, key) {
		if len(p.Images) >= max {
			return nil, ErrTooManyImages
		}
		p.Images = append(append([]Image(nil), p.Images...), Image{Key: key})
		r.products[id] = p
	}
	p.Images = append([]Image(nil), p.Images...)
	return &p, nil
}

func (r *fakeRepository) RemoveProductImage(ctx context.Context, id string, key string) (*Product, error) {
	p, ok := r.products[id]
	if !ok {
		return nil, ErrNotFound
	}
	images := []Image{}
	for _, img := range p.Images {
		if img.Key != key {
			images = append(images, img)
		}
	}
	if len(images) == len(p.Images) {
		return nil, ErrImageNotFound
	}
	p.Images = images
	r.products[id] = p
	p.Images = append([]Image(nil), images...)
	return &p, nil
}

type fakeObject struct {
	data        []byte
	contentType string
}

type presignCall struct {
	key, contentType string
	maxBytes         int64
	expires          time.Duration
}

// fakeStorage is an in-memory Storage that records presign and delete calls
type fakeStorage struct {
	objects map[string]fakeObject
	presign []presignCall
	deleted []string

	presignErr, statErr, copyErr, deleteErr error
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{objects: map[string]fakeObject{}}
}

func (s *fakeStorage) PresignUpload(ctx context.Context, key string, contentType string, maxBytes int64, expires time.Duration) (*UploadForm, error) {
	if s.presignErr != nil {
		return nil, s.presignErr
	}
	s.presign = append(s.presign, presignCall{key, contentType, maxBytes, expires})
	return &UploadForm{
		URL:       "https://bucket.test",
		Fields:    map[string]string{"key": key, "Content-Type": contentType},
		Key:       key,
		MaxBytes:  maxBytes,
		ExpiresAt: time.Now().Add(expires),
	}, nil
}

func (s *fakeStorage) Stat(ctx context.Context, key string) (*ObjectInfo, error) {
	if s.statErr != nil {
		return nil, s.statErr
	}
	o, ok := s.objects[key]
	if !ok {
		return nil, ErrObjectNotFound
	}
	return &ObjectInfo{Size: int64(len(o.data)), ContentType: o.contentType}, nil
}

func (s *fakeStorage) ReadPrefix(ctx context.Context, key string, n int64) ([]byte, error) {
	o, ok := s.objects[key]
	if !ok {
		return nil, ErrObjectNotFound
	}
	if int64(len(o.data)) < n {
		n = int64(len(o.data))
	}
	return o.data[:n], nil
}

func (s *fakeStorage) Copy(ctx context.Context, src string, dst string) error {
	if s.copyErr != nil {
		return s.copyErr
	}
	o, ok := s.objects[src]
	if !ok {
		return ErrObjectNotFound
	}
	s.objects[dst] = o
	return nil
}

func (s *fakeStorage) Delete(ctx context.Context, key string) error {
	s.deleted = append(s.deleted, key)
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.objects, key)
	return nil
}

func (s *fakeStorage) PublicURL(key string) string { return "https://img.test/" + key }

func (s *fakeStorage) wasDeleted(key string) bool {
	for _, k := range s.deleted {
		if k == key {
			return true
		}
	}
	return false
}

// --- Test data ---

func encodePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// webpHeader is the start of a WebP file, enough for content sniffing
var webpHeader = []byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00")

type imageEnv struct {
	repo    *fakeRepository
	storage *fakeStorage
	service Service
	product Product
}

// newImageEnv returns a service with one product that has the given number of images
func newImageEnv(t *testing.T, images int) *imageEnv {
	t.Helper()
	repo := newFakeRepository()
	storage := newFakeStorage()
	p := Product{ID: uuid.Must(uuid.NewV7()).String(), Name: "Mouse", Price: 10, Images: []Image{}}
	for i := 0; i < images; i++ {
		p.Images = append(p.Images, Image{Key: fmt.Sprintf("products/%s/%s.png", p.ID, uuid.Must(uuid.NewV7()))})
	}
	repo.products[p.ID] = p
	return &imageEnv{repo: repo, storage: storage, service: NewService(repo, storage), product: p}
}

// upload stores a file at a valid upload key of the product, as the browser would
func (e *imageEnv) upload(ext string, contentType string, data []byte) string {
	key := fmt.Sprintf("uploads/%s/%s.%s", e.product.ID, uuid.Must(uuid.NewV7()), ext)
	e.storage.objects[key] = fakeObject{data: data, contentType: contentType}
	return key
}

func (e *imageEnv) storedImages() []Image {
	return e.repo.products[e.product.ID].Images
}

// --- RequestImageUpload ---

func TestRequestImageUpload(t *testing.T) {
	for contentType, ext := range map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp"} {
		t.Run(contentType, func(t *testing.T) {
			env := newImageEnv(t, 0)

			form, err := env.service.RequestImageUpload(context.Background(), env.product.ID, contentType)

			if err != nil {
				t.Fatal(err)
			}
			if len(env.storage.presign) != 1 {
				t.Fatalf("presign calls = %d, want 1", len(env.storage.presign))
			}
			call := env.storage.presign[0]
			if call.contentType != contentType || call.maxBytes != MaxImageBytes || call.expires != UploadExpiry {
				t.Errorf("presigned %+v, want type %s, %d bytes, %v", call, contentType, MaxImageBytes, UploadExpiry)
			}
			// The key must be one that ConfirmImageUpload accepts for this product
			m := uploadKeyPattern.FindStringSubmatch(form.Key)
			if m == nil || m[1] != env.product.ID || m[3] != ext {
				t.Errorf("key %q is not uploads/%s/<uuid>.%s", form.Key, env.product.ID, ext)
			}
		})
	}
}

func TestRequestImageUploadKeysAreUnique(t *testing.T) {
	env := newImageEnv(t, 0)
	a, _ := env.service.RequestImageUpload(context.Background(), env.product.ID, "image/png")
	b, _ := env.service.RequestImageUpload(context.Background(), env.product.ID, "image/png")
	if a.Key == b.Key {
		t.Fatalf("two uploads got the same key %q", a.Key)
	}
}

func TestRequestImageUploadErrors(t *testing.T) {
	ctx := context.Background()

	for _, ct := range []string{"", "image/gif", "image/svg+xml", "text/html", "IMAGE/PNG", "image/png; charset=utf-8", " image/png", "application/octet-stream"} {
		t.Run("type "+ct, func(t *testing.T) {
			env := newImageEnv(t, 0)
			if _, err := env.service.RequestImageUpload(ctx, env.product.ID, ct); !errors.Is(err, ErrUnsupportedImageType) {
				t.Fatalf("error = %v, want ErrUnsupportedImageType", err)
			}
			if len(env.storage.presign) != 0 {
				t.Fatal("no form must be presigned")
			}
		})
	}

	// Ids end up in object keys, so anything but a canonical UUID is rejected before any call
	for _, id := range []string{"", "nope", "../../etc", "a/b", strings.ToUpper(uuid.NewString()), "{" + uuid.NewString() + "}", "urn:uuid:" + uuid.NewString()} {
		t.Run("product id "+id, func(t *testing.T) {
			env := newImageEnv(t, 0)
			if _, err := env.service.RequestImageUpload(ctx, id, "image/png"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("error = %v, want ErrNotFound", err)
			}
			if env.repo.lastCall != "" {
				t.Error("an invalid id must not reach the repository")
			}
		})
	}

	t.Run("missing product", func(t *testing.T) {
		env := newImageEnv(t, 0)
		if _, err := env.service.RequestImageUpload(ctx, uuid.NewString(), "image/png"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("one image below the limit", func(t *testing.T) {
		env := newImageEnv(t, MaxImagesPerProduct-1)
		if _, err := env.service.RequestImageUpload(ctx, env.product.ID, "image/png"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("product at the limit", func(t *testing.T) {
		env := newImageEnv(t, MaxImagesPerProduct)
		if _, err := env.service.RequestImageUpload(ctx, env.product.ID, "image/png"); !errors.Is(err, ErrTooManyImages) {
			t.Fatalf("error = %v, want ErrTooManyImages", err)
		}
		if len(env.storage.presign) != 0 {
			t.Fatal("no form must be presigned")
		}
	})

	t.Run("storage error", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.storage.presignErr = errors.New("no credentials")
		if _, err := env.service.RequestImageUpload(ctx, env.product.ID, "image/png"); err == nil {
			t.Fatal("want error")
		}
	})
}

// --- ConfirmImageUpload ---

func TestConfirmImageUpload(t *testing.T) {
	tests := []struct {
		ext, contentType string
		data             func(t *testing.T) []byte
	}{
		{"png", "image/png", encodePNG},
		{"jpg", "image/jpeg", encodeJPEG},
		{"webp", "image/webp", func(*testing.T) []byte { return webpHeader }},
	}
	for _, tt := range tests {
		t.Run(tt.contentType, func(t *testing.T) {
			env := newImageEnv(t, 1)
			key := env.upload(tt.ext, tt.contentType, tt.data(t))

			p, err := env.service.ConfirmImageUpload(context.Background(), env.product.ID, key)

			if err != nil {
				t.Fatal(err)
			}
			wantKey := "products/" + strings.TrimPrefix(key, "uploads/")
			if len(p.Images) != 2 || p.Images[1].Key != wantKey {
				t.Fatalf("images = %+v, want the existing one and %s", p.Images, wantKey)
			}
			for _, img := range p.Images {
				if img.URL != "https://img.test/"+img.Key {
					t.Errorf("image %s has URL %q", img.Key, img.URL)
				}
			}
			if _, ok := env.storage.objects[wantKey]; !ok {
				t.Error("file was not copied to products/")
			}
			if _, ok := env.storage.objects[key]; ok {
				t.Error("the upload must be deleted once confirmed")
			}
			if got := env.storedImages(); len(got) != 2 || got[1].URL != "" {
				t.Errorf("stored images = %+v; URLs must not be stored", got)
			}
		})
	}
}

func TestConfirmImageUploadMaximumSize(t *testing.T) {
	env := newImageEnv(t, 0)
	data := append(encodePNG(t), make([]byte, MaxImageBytes)...)[:MaxImageBytes]
	key := env.upload("png", "image/png", data)

	if _, err := env.service.ConfirmImageUpload(context.Background(), env.product.ID, key); err != nil {
		t.Fatalf("a file of exactly %d bytes must be accepted: %v", MaxImageBytes, err)
	}
}

func TestConfirmImageUploadInvalidKeys(t *testing.T) {
	env := newImageEnv(t, 0)
	id, other, image := env.product.ID, uuid.NewString(), uuid.NewString()

	for _, key := range []string{
		"",
		"uploads/" + id + "/" + image,                           // no extension
		"uploads/" + id + "/" + image + ".gif",                  // unsupported extension
		"uploads/" + id + "/" + image + ".PNG",                  // extensions are lowercase
		"uploads/" + other + "/" + image + ".png",               // another product
		"products/" + id + "/" + image + ".png",                 // an already confirmed image
		"/uploads/" + id + "/" + image + ".png",                 // leading slash
		"uploads/" + id + "/" + image + ".png/x",                // extra segment
		"uploads/" + id + "/../" + other + "/" + image + ".png", // path traversal
		"uploads/" + id + "/" + image + ".png\n",                // trailing newline
		"uploads/" + id + "/x.png",                              // not a generated image id
	} {
		t.Run(fmt.Sprintf("%q", key), func(t *testing.T) {
			env.storage.objects[key] = fakeObject{data: encodePNG(t), contentType: "image/png"}

			_, err := env.service.ConfirmImageUpload(context.Background(), id, key)

			if !errors.Is(err, ErrInvalidUploadKey) {
				t.Fatalf("error = %v, want ErrInvalidUploadKey", err)
			}
			if len(env.storage.deleted) != 0 || len(env.storedImages()) != 0 {
				t.Fatal("an invalid key must not touch storage or the product")
			}
		})
	}
}

func TestConfirmImageUploadMissingProduct(t *testing.T) {
	env := newImageEnv(t, 0)
	missing := uuid.NewString()
	key := fmt.Sprintf("uploads/%s/%s.png", missing, uuid.NewString())
	env.storage.objects[key] = fakeObject{data: encodePNG(t), contentType: "image/png"}

	if _, err := env.service.ConfirmImageUpload(context.Background(), missing, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestConfirmImageUploadRejectsInvalidFiles(t *testing.T) {
	html := []byte("<html><script>alert(1)</script></html>")
	tests := []struct {
		name, ext, contentType string
		data                   func(t *testing.T) []byte
	}{
		{"empty file", "png", "image/png", func(*testing.T) []byte { return nil }},
		{"one byte over the maximum", "png", "image/png", func(t *testing.T) []byte {
			return append(encodePNG(t), make([]byte, MaxImageBytes)...)[:MaxImageBytes+1]
		}},
		{"stored type differs from the key", "png", "image/jpeg", encodePNG},
		{"stored without type", "png", "", encodePNG},
		{"HTML declared as PNG", "png", "image/png", func(*testing.T) []byte { return html }},
		{"JPEG contents with a PNG key", "png", "image/png", encodeJPEG},
		{"PNG contents with a JPEG key", "jpg", "image/jpeg", encodePNG},
		{"truncated PNG signature", "png", "image/png", func(t *testing.T) []byte { return encodePNG(t)[:4] }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newImageEnv(t, 0)
			key := env.upload(tt.ext, tt.contentType, tt.data(t))

			_, err := env.service.ConfirmImageUpload(context.Background(), env.product.ID, key)

			if !errors.Is(err, ErrInvalidImage) {
				t.Fatalf("error = %v, want ErrInvalidImage", err)
			}
			if !env.storage.wasDeleted(key) {
				t.Error("an invalid upload must be deleted")
			}
			if len(env.storedImages()) != 0 || len(env.storage.objects) != 0 {
				t.Error("an invalid upload must not be added nor copied")
			}
		})
	}
}

func TestConfirmImageUploadErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("file never uploaded", func(t *testing.T) {
		env := newImageEnv(t, 0)
		key := fmt.Sprintf("uploads/%s/%s.png", env.product.ID, uuid.NewString())
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); !errors.Is(err, ErrUploadNotFound) {
			t.Fatalf("error = %v, want ErrUploadNotFound", err)
		}
	})

	t.Run("confirmed twice", func(t *testing.T) {
		env := newImageEnv(t, 0)
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); err != nil {
			t.Fatal(err)
		}
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); !errors.Is(err, ErrUploadNotFound) {
			t.Fatalf("error = %v, want ErrUploadNotFound", err)
		}
		if len(env.storedImages()) != 1 {
			t.Fatalf("images = %d, want 1", len(env.storedImages()))
		}
	})

	t.Run("product already at the limit", func(t *testing.T) {
		env := newImageEnv(t, MaxImagesPerProduct)
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); !errors.Is(err, ErrTooManyImages) {
			t.Fatalf("error = %v, want ErrTooManyImages", err)
		}
		if _, ok := env.storage.objects[key]; ok {
			t.Error("the upload must be deleted, it can never be confirmed")
		}
	})

	// Another upload was confirmed between the check and the update
	t.Run("limit reached concurrently", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.repo.addErr = ErrTooManyImages
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); !errors.Is(err, ErrTooManyImages) {
			t.Fatalf("error = %v, want ErrTooManyImages", err)
		}
		if len(env.storage.objects) != 0 {
			t.Errorf("both the copy and the upload must be deleted, left %v", env.storage.objects)
		}
	})

	t.Run("repository error keeps the upload for a retry", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.repo.addErr = errors.New("elasticsearch down")
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); err == nil {
			t.Fatal("want error")
		}
		if _, ok := env.storage.objects[key]; !ok {
			t.Error("the upload must be kept")
		}
		if len(env.storage.objects) != 1 {
			t.Errorf("the copy must be deleted, objects: %v", env.storage.objects)
		}
	})

	t.Run("storage error", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.storage.statErr = errors.New("connection refused")
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); err == nil || errors.Is(err, ErrUploadNotFound) {
			t.Fatalf("error = %v, want the storage error", err)
		}
	})

	t.Run("copy fails", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.storage.copyErr = errors.New("access denied")
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); err == nil {
			t.Fatal("want error")
		}
		if len(env.storedImages()) != 0 {
			t.Error("the image must not be added without its file")
		}
	})

	t.Run("upload vanishes before the copy", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.storage.copyErr = ErrObjectNotFound
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); !errors.Is(err, ErrUploadNotFound) {
			t.Fatalf("error = %v, want ErrUploadNotFound", err)
		}
	})

	t.Run("deleting the upload fails after success", func(t *testing.T) {
		env := newImageEnv(t, 0)
		env.storage.deleteErr = errors.New("timeout")
		key := env.upload("png", "image/png", encodePNG(t))
		if _, err := env.service.ConfirmImageUpload(ctx, env.product.ID, key); err != nil {
			t.Fatalf("the lifecycle rule removes leftover uploads, so this must succeed: %v", err)
		}
	})
}

// --- RemoveProductImage ---

func TestRemoveProductImage(t *testing.T) {
	env := newImageEnv(t, 3)
	removed := env.product.Images[1].Key

	p, err := env.service.RemoveProductImage(context.Background(), env.product.ID, removed)

	if err != nil {
		t.Fatal(err)
	}
	if len(p.Images) != 2 || p.Images[0].Key != env.product.Images[0].Key || p.Images[1].Key != env.product.Images[2].Key {
		t.Fatalf("images = %+v, want the first and the last, in order", p.Images)
	}
	if p.Images[0].URL == "" {
		t.Error("remaining images must have URLs")
	}
	if !env.storage.wasDeleted(removed) {
		t.Error("the file must be deleted")
	}
}

func TestRemoveProductImageErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("key not in the product", func(t *testing.T) {
		env := newImageEnv(t, 1)
		other := fmt.Sprintf("products/%s/%s.png", uuid.NewString(), uuid.NewString())
		if _, err := env.service.RemoveProductImage(ctx, env.product.ID, other); !errors.Is(err, ErrImageNotFound) {
			t.Fatalf("error = %v, want ErrImageNotFound", err)
		}
		// Otherwise any object in the bucket could be deleted through any product
		if len(env.storage.deleted) != 0 {
			t.Fatal("nothing must be deleted from storage")
		}
	})

	t.Run("invalid product id", func(t *testing.T) {
		env := newImageEnv(t, 1)
		if _, err := env.service.RemoveProductImage(ctx, "nope", env.product.Images[0].Key); !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("missing product", func(t *testing.T) {
		env := newImageEnv(t, 0)
		if _, err := env.service.RemoveProductImage(ctx, uuid.NewString(), "products/x.png"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("deleting the file fails", func(t *testing.T) {
		env := newImageEnv(t, 1)
		env.storage.deleteErr = errors.New("timeout")
		p, err := env.service.RemoveProductImage(ctx, env.product.ID, env.product.Images[0].Key)
		if err != nil || len(p.Images) != 0 {
			t.Fatalf("got (%+v, %v); an orphan file must not fail the request", p, err)
		}
	})
}

// --- URLs in reads ---

func TestReadsFillImageURLs(t *testing.T) {
	env := newImageEnv(t, 2)
	ctx := context.Background()
	check := func(name string, products []Product) {
		t.Helper()
		if len(products) != 1 || len(products[0].Images) != 2 {
			t.Fatalf("%s: got %+v", name, products)
		}
		for _, img := range products[0].Images {
			if img.URL != "https://img.test/"+img.Key {
				t.Errorf("%s: image %s has URL %q", name, img.Key, img.URL)
			}
		}
	}

	p, err := env.service.GetProduct(ctx, env.product.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("get", []Product{*p})
	list, _, _ := env.service.GetProducts(ctx, 0, 0)
	check("list", list)
	search, _, _ := env.service.SearchProducts(ctx, "mouse", 0, 0)
	check("search", search)
	byIDs, _ := env.service.GetProductsWithIDs(ctx, []string{env.product.ID})
	check("ids", byIDs)

	if env.storedImages()[0].URL != "" {
		t.Error("URLs must not be written back to the repository")
	}
}

func TestProductsWithoutImagesHaveAnEmptyList(t *testing.T) {
	repo := newFakeRepository()
	repo.products["p"] = Product{ID: "p", Name: "Old product"} // Images is nil, as for documents indexed before images existed
	p, err := NewService(repo, newFakeStorage()).GetProduct(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if p.Images == nil {
		t.Fatal("images must be an empty list, not nil")
	}
}
