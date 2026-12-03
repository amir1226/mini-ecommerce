package catalog

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGRPCImageUploadFlow(t *testing.T) {
	env := newImageEnv(t, 0)
	client := startTestServer(t, env.service)
	ctx := context.Background()

	form, err := client.RequestImageUpload(ctx, env.product.ID, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if form.URL != "https://bucket.test" || form.Fields["key"] != form.Key || form.Fields["Content-Type"] != "image/png" {
		t.Errorf("form = %+v", form)
	}
	if form.MaxBytes != MaxImageBytes {
		t.Errorf("maxBytes = %d, want %d", form.MaxBytes, MaxImageBytes)
	}
	// Sent as Unix seconds
	if d := time.Until(form.ExpiresAt); d < UploadExpiry-5*time.Second || d > UploadExpiry {
		t.Errorf("expiresAt is %v from now, want about %v", d, UploadExpiry)
	}

	// The browser uploads the file
	env.storage.objects[form.Key] = fakeObject{data: encodePNG(t), contentType: "image/png"}

	p, err := client.ConfirmImageUpload(ctx, env.product.ID, form.Key)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Images) != 1 || p.Images[0].URL != "https://img.test/"+p.Images[0].Key {
		t.Fatalf("images = %+v", p.Images)
	}

	got, err := client.GetProduct(ctx, env.product.ID)
	if err != nil || len(got.Images) != 1 || got.Images[0] != p.Images[0] {
		t.Fatalf("GetProduct = %+v, %v; want the confirmed image", got, err)
	}

	p, err = client.RemoveProductImage(ctx, env.product.ID, p.Images[0].Key)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Images) != 0 {
		t.Fatalf("images = %+v, want none", p.Images)
	}
}

func TestGRPCImageErrorCodes(t *testing.T) {
	env := newImageEnv(t, 0)
	full := newImageEnv(t, MaxImagesPerProduct)
	client := startTestServer(t, env.service)
	fullClient := startTestServer(t, full.service)
	ctx := context.Background()
	id := env.product.ID
	uploadKey := func() string { return fmt.Sprintf("uploads/%s/%s.png", id, uuid.NewString()) }

	tests := []struct {
		name string
		call func() error
		want codes.Code
	}{
		{"unsupported type", func() error {
			_, err := client.RequestImageUpload(ctx, id, "image/gif")
			return err
		}, codes.InvalidArgument},
		{"upload for a missing product", func() error {
			_, err := client.RequestImageUpload(ctx, uuid.NewString(), "image/png")
			return err
		}, codes.NotFound},
		{"upload for a full product", func() error {
			_, err := fullClient.RequestImageUpload(ctx, full.product.ID, "image/png")
			return err
		}, codes.FailedPrecondition},
		{"confirm with an invalid key", func() error {
			_, err := client.ConfirmImageUpload(ctx, id, "products/../x.png")
			return err
		}, codes.InvalidArgument},
		{"confirm a file never uploaded", func() error {
			_, err := client.ConfirmImageUpload(ctx, id, uploadKey())
			return err
		}, codes.NotFound},
		{"confirm a file that is not an image", func() error {
			key := uploadKey()
			env.storage.objects[key] = fakeObject{data: []byte("<html>"), contentType: "image/png"}
			_, err := client.ConfirmImageUpload(ctx, id, key)
			return err
		}, codes.InvalidArgument},
		{"remove an image the product does not have", func() error {
			_, err := client.RemoveProductImage(ctx, id, "products/x.png")
			return err
		}, codes.NotFound},
		{"remove from a missing product", func() error {
			_, err := client.RemoveProductImage(ctx, uuid.NewString(), "products/x.png")
			return err
		}, codes.NotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); status.Code(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", status.Code(err), err, tt.want)
			}
		})
	}
}

func TestGRPCImageStorageErrorsAreHidden(t *testing.T) {
	env := newImageEnv(t, 0)
	env.storage.presignErr = errors.New("failed to retrieve credentials: no EC2 IMDS role found")
	client := startTestServer(t, env.service)

	_, err := client.RequestImageUpload(context.Background(), env.product.ID, "image/png")

	st := status.Convert(err)
	if st.Code() != codes.Internal || st.Message() != "internal error" {
		t.Fatalf("got %v %q, want Internal with a generic message", st.Code(), st.Message())
	}
}
