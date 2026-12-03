//go:build integration

package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/amir1226/mini-ecommerce/internal/testutil"
	"github.com/google/uuid"
)

func imageKeys(p *Product) []string {
	keys := make([]string, len(p.Images))
	for i, img := range p.Images {
		keys[i] = img.Key
	}
	return keys
}

func TestRepositoryAddProductImage(t *testing.T) {
	r := newTestRepository(t)
	ctx := context.Background()
	p := product("Mouse", "", 10)
	put(t, r, p)

	got, err := r.AddProductImage(ctx, p.ID, "products/a.png", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err = r.AddProductImage(ctx, p.ID, "products/b.png", 3)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(imageKeys(got)) != "[products/a.png products/b.png]" {
		t.Fatalf("images = %v, want both in insertion order", imageKeys(got))
	}
	// Name and price must not be lost by the partial update
	if got.Name != "Mouse" || got.Price != 10 {
		t.Errorf("product changed: %+v", got)
	}

	t.Run("adding the same key again is a no-op", func(t *testing.T) {
		got, err := r.AddProductImage(ctx, p.ID, "products/a.png", 3)
		if err != nil || len(got.Images) != 2 {
			t.Fatalf("got %v, %v; want the same 2 images", imageKeys(got), err)
		}
	})

	t.Run("the limit is enforced", func(t *testing.T) {
		if _, err := r.AddProductImage(ctx, p.ID, "products/c.png", 3); err != nil {
			t.Fatal(err)
		}
		if _, err := r.AddProductImage(ctx, p.ID, "products/d.png", 3); !errors.Is(err, ErrTooManyImages) {
			t.Fatalf("error = %v, want ErrTooManyImages", err)
		}
		// An existing key is still fine at the limit
		if _, err := r.AddProductImage(ctx, p.ID, "products/c.png", 3); err != nil {
			t.Fatalf("existing key at the limit: %v", err)
		}
	})

	t.Run("reads return the images", func(t *testing.T) {
		refresh(t, r)
		byID, _ := r.GetProductByID(ctx, p.ID)
		list, _, _ := r.ListProducts(ctx, 0, 10)
		byIDs, _ := r.ListProductsWithIDs(ctx, []string{p.ID})
		search, _, _ := r.SearchProducts(ctx, "mouse", 0, 10)
		for name, products := range map[string][]Product{"get": {*byID}, "list": list, "ids": byIDs, "search": search} {
			if len(products) != 1 || len(products[0].Images) != 3 {
				t.Errorf("%s: got %+v, want 3 images", name, products)
			}
		}
	})

	t.Run("missing product", func(t *testing.T) {
		if _, err := r.AddProductImage(ctx, uuid.NewString(), "products/a.png", 3); !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})
}

// The limit is checked inside Elasticsearch, so confirming many uploads at the
// same time cannot exceed it nor lose images
func TestRepositoryAddProductImageConcurrently(t *testing.T) {
	r := newTestRepository(t)
	p := product("Mouse", "", 10)
	put(t, r, p)
	const max, attempts = 5, 12

	var wg sync.WaitGroup
	errs := make(chan error, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := r.AddProductImage(context.Background(), p.ID, fmt.Sprintf("products/%d.png", i), max)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)

	added, full := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			added++
		case errors.Is(err, ErrTooManyImages):
			full++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	got, err := r.GetProductByID(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if added != max || full != attempts-max || len(got.Images) != max {
		t.Fatalf("added %d, rejected %d, stored %d images; want %d, %d, %d", added, full, len(got.Images), max, attempts-max, max)
	}
}

func TestRepositoryRemoveProductImage(t *testing.T) {
	r := newTestRepository(t)
	ctx := context.Background()
	p := product("Mouse", "", 10)
	put(t, r, p)
	for _, k := range []string{"products/a.png", "products/b.png", "products/c.png"} {
		if _, err := r.AddProductImage(ctx, p.ID, k, 8); err != nil {
			t.Fatal(err)
		}
	}

	got, err := r.RemoveProductImage(ctx, p.ID, "products/b.png")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(imageKeys(got)) != "[products/a.png products/c.png]" {
		t.Fatalf("images = %v", imageKeys(got))
	}

	if _, err := r.RemoveProductImage(ctx, p.ID, "products/b.png"); !errors.Is(err, ErrImageNotFound) {
		t.Errorf("removing twice: %v, want ErrImageNotFound", err)
	}
	// Keys are compared whole, not as prefixes or patterns
	if _, err := r.RemoveProductImage(ctx, p.ID, "products/"); !errors.Is(err, ErrImageNotFound) {
		t.Errorf("prefix: %v, want ErrImageNotFound", err)
	}
	if _, err := r.RemoveProductImage(ctx, uuid.NewString(), "products/a.png"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing product: %v, want ErrNotFound", err)
	}

	t.Run("product without images", func(t *testing.T) {
		bare := product("Teclado", "", 5)
		put(t, r, bare)
		if _, err := r.RemoveProductImage(ctx, bare.ID, "products/a.png"); !errors.Is(err, ErrImageNotFound) {
			t.Fatalf("error = %v, want ErrImageNotFound", err)
		}
	})
}

func TestImageOperationsOnMissingIndex(t *testing.T) {
	r := newTestRepository(t)
	r.index = "test_missing_" + testutil.RandomSuffix(t)

	if _, err := r.AddProductImage(context.Background(), uuid.NewString(), "products/a.png", 8); !errors.Is(err, ErrNotFound) {
		t.Errorf("add: %v, want ErrNotFound", err)
	}
	if _, err := r.RemoveProductImage(context.Background(), uuid.NewString(), "products/a.png"); !errors.Is(err, ErrNotFound) {
		t.Errorf("remove: %v, want ErrNotFound", err)
	}
}

// Indexes created before images existed get the field added on startup, with
// the same mapping as new indexes
func TestImagesMappingIsAddedToExistingIndex(t *testing.T) {
	index := testutil.TempElasticsearchIndex(t, esURL())
	oldMapping := `{"mappings":{"properties":{"name":{"type":"text"},"description":{"type":"text"},"price":{"type":"double"}}}}`
	req, _ := http.NewRequest(http.MethodPut, esURL()+"/"+index, bytes.NewReader([]byte(oldMapping)))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("creating the old index: HTTP %d", res.StatusCode)
	}

	r, err := newElasticSearchRepository(context.Background(), esURL(), index)
	if err != nil {
		t.Fatal(err)
	}

	mres, err := r.client.Indices.GetMapping(r.client.Indices.GetMapping.WithIndex(index))
	if err != nil {
		t.Fatal(err)
	}
	defer mres.Body.Close()
	var mapping map[string]struct {
		Mappings struct {
			Properties map[string]struct {
				Type  string `json:"type"`
				Index *bool  `json:"index"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	if err := json.NewDecoder(mres.Body).Decode(&mapping); err != nil {
		t.Fatal(err)
	}
	images := mapping[index].Mappings.Properties["images"]
	if images.Type != "keyword" || images.Index == nil || *images.Index {
		t.Fatalf("images mapping = %+v, want a keyword that is not indexed", images)
	}
}
