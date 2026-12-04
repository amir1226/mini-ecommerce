package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/99designs/gqlgen/client"
	catalogpb "github.com/amir1226/mini-ecommerce/catalog/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *fakeCatalog) recordImageCall(call string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.imageCalls = append(s.imageCalls, call)
	return s.imageErr
}

func (s *fakeCatalog) RequestImageUpload(ctx context.Context, r *catalogpb.RequestImageUploadRequest) (*catalogpb.RequestImageUploadResponse, error) {
	if err := s.recordImageCall("request " + r.ProductId + " " + r.ContentType); err != nil {
		return nil, err
	}
	return &catalogpb.RequestImageUploadResponse{
		Url:       "http://localhost:9000/product-images",
		Fields:    map[string]string{"policy": "p", "key": "uploads/k.png", "Content-Type": r.ContentType, "X-Amz-Signature": "s"},
		Key:       "uploads/k.png",
		MaxBytes:  5 << 20,
		ExpiresAt: 1795400000,
	}, nil
}

func (s *fakeCatalog) ConfirmImageUpload(ctx context.Context, r *catalogpb.ConfirmImageUploadRequest) (*catalogpb.ConfirmImageUploadResponse, error) {
	if err := s.recordImageCall("confirm " + r.ProductId + " " + r.Key); err != nil {
		return nil, err
	}
	return &catalogpb.ConfirmImageUploadResponse{Product: &catalogpb.Product{
		Id: r.ProductId, Name: "Mouse", Price: 1,
		Images: []*catalogpb.Image{{Key: "products/k.png", Url: "http://img/products/k.png"}},
	}}, nil
}

func (s *fakeCatalog) RemoveProductImage(ctx context.Context, r *catalogpb.RemoveProductImageRequest) (*catalogpb.RemoveProductImageResponse, error) {
	if err := s.recordImageCall("remove " + r.ProductId + " " + r.Key); err != nil {
		return nil, err
	}
	return &catalogpb.RemoveProductImageResponse{Product: &catalogpb.Product{Id: r.ProductId, Name: "Mouse", Price: 1}}, nil
}

func TestRequestProductImageUpload(t *testing.T) {
	env := newGatewayEnv(t)
	var r struct {
		RequestProductImageUpload struct {
			URL       string
			Key       string
			MaxBytes  int
			ExpiresAt string
			Fields    []struct{ Name, Value string }
		}
	}

	env.admin.MustPost(`mutation { requestProductImageUpload(input: {productId: "p1", contentType: "image/png"}) {
		url key maxBytes expiresAt fields { name value } } }`, &r)

	got := r.RequestProductImageUpload
	if env.catalog.imageCalls[0] != "request p1 image/png" {
		t.Errorf("catalog got %q", env.catalog.imageCalls[0])
	}
	if got.URL != "http://localhost:9000/product-images" || got.Key != "uploads/k.png" || got.MaxBytes != 5<<20 {
		t.Errorf("got %+v", got)
	}
	if want := time.Unix(1795400000, 0).UTC().Format(time.RFC3339); got.ExpiresAt != want {
		t.Errorf("expiresAt = %s, want %s", got.ExpiresAt, want)
	}
	// Sorted by name, so that the response does not change between calls
	var names []string
	for _, f := range got.Fields {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "Content-Type,X-Amz-Signature,key,policy" {
		t.Errorf("fields = %v", names)
	}
}

func TestConfirmAndRemoveProductImage(t *testing.T) {
	env := newGatewayEnv(t)
	type product struct {
		ID     string
		Images []struct{ Key, URL string }
	}

	var confirmed struct{ ConfirmProductImageUpload product }
	env.admin.MustPost(`mutation { confirmProductImageUpload(input: {productId: "p1", key: "uploads/k.png"}) { id images { key url } } }`, &confirmed)
	if p := confirmed.ConfirmProductImageUpload; len(p.Images) != 1 || p.Images[0].URL != "http://img/products/k.png" {
		t.Errorf("confirm returned %+v", p)
	}

	var removed struct{ RemoveProductImage product }
	env.admin.MustPost(`mutation { removeProductImage(input: {productId: "p1", key: "products/k.png"}) { id images { key } } }`, &removed)
	// No images is an empty list, not null
	if p := removed.RemoveProductImage; p.ID != "p1" || p.Images == nil || len(p.Images) != 0 {
		t.Errorf("remove returned %+v", p)
	}

	want := []string{"confirm p1 uploads/k.png", "remove p1 products/k.png"}
	if strings.Join(env.catalog.imageCalls, "|") != strings.Join(want, "|") {
		t.Errorf("catalog calls = %v, want %v", env.catalog.imageCalls, want)
	}
}

func TestImageMutationErrors(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{"limit reached is shown", status.Error(codes.FailedPrecondition, "a product can have at most 8 images"), "at most 8 images"},
		{"validation is shown", status.Error(codes.InvalidArgument, "image type must be image/jpeg, image/png or image/webp"), "image type must be"},
		{"not found is shown", status.Error(codes.NotFound, "image not found in this product"), "image not found"},
		{"internal errors are hidden", status.Error(codes.Internal, "S3: AccessDenied for arn:aws:iam::123:role/x"), "internal error"},
		{"other errors are hidden", errors.New("boom"), "internal error"},
	}
	mutations := map[string]string{
		"request": `mutation { requestProductImageUpload(input: {productId: "p", contentType: "image/png"}) { key } }`,
		"confirm": `mutation { confirmProductImageUpload(input: {productId: "p", key: "k"}) { id } }`,
		"remove":  `mutation { removeProductImage(input: {productId: "p", key: "k"}) { id } }`,
	}
	for _, tt := range tests {
		for op, mutation := range mutations {
			t.Run(op+"/"+tt.name, func(t *testing.T) {
				env := newGatewayEnv(t)
				env.catalog.imageErr = tt.err
				var r map[string]any

				err := env.admin.Post(mutation, &r)

				if err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
					t.Fatalf("error = %v, want %q", err, tt.wantMsg)
				}
				if strings.Contains(err.Error(), "arn:aws") {
					t.Fatal("internal details leaked")
				}
			})
		}
	}
}

func TestProductsIncludeImages(t *testing.T) {
	env := newGatewayEnv(t)
	env.catalog.products = []*catalogpb.Product{
		{Id: "a", Name: "A", Price: 1, Images: []*catalogpb.Image{{Key: "products/a/1.png", Url: "http://img/1"}, {Key: "products/a/2.png", Url: "http://img/2"}}},
		{Id: "b", Name: "B", Price: 1},
	}
	var r struct {
		Products struct {
			Items []struct {
				ID     string
				Images []struct{ Key, URL string }
			}
		}
	}

	env.admin.MustPost(`{ products { items { id images { key url } } } }`, &r, client.Path("/"))

	items := r.Products.Items
	if len(items) != 2 || len(items[0].Images) != 2 || items[0].Images[1].URL != "http://img/2" {
		t.Fatalf("got %+v", items)
	}
	if items[1].Images == nil || len(items[1].Images) != 0 {
		t.Errorf("a product without images must have an empty list, got %+v", items[1].Images)
	}
}
