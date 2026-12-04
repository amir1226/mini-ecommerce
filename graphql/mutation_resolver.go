package main

import (
	"context"
	"errors"
	"sort"

	"github.com/amir1226/mini-ecommerce/order"
)

type mutationResolver struct {
	server *Server
}

func (r *mutationResolver) Register(ctx context.Context, input RegisterInput) (*AuthPayload, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	session, err := r.server.accountClient.Register(ctx, input.Name, input.Email, input.Password)
	if err != nil {
		return nil, grpcError("register", err)
	}
	return toAuthPayload(session), nil
}

func (r *mutationResolver) Login(ctx context.Context, input LoginInput) (*AuthPayload, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	session, err := r.server.accountClient.Login(ctx, input.Email, input.Password)
	if err != nil {
		return nil, grpcError("login", err)
	}
	return toAuthPayload(session), nil
}

func (r *mutationResolver) CreateProduct(ctx context.Context, input ProductInput) (*Product, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	p, err := r.server.catalogClient.PostProduct(ctx, input.Name, input.Description, input.Price)
	if err != nil {
		return nil, grpcError("create product", err)
	}
	return toGraphQLProduct(*p), nil
}

func (r *mutationResolver) CreateOrder(ctx context.Context, input OrderInput) (*Order, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	products := make([]order.OrderedProduct, 0, len(input.Products))
	for _, p := range input.Products {
		if p.Quantity <= 0 {
			return nil, errors.New("quantity must be greater than 0")
		}
		products = append(products, order.OrderedProduct{
			ID:       p.ID,
			Quantity: uint32(p.Quantity),
		})
	}

	o, err := r.server.orderClient.PostOrder(ctx, user.AccountID, products)
	if err != nil {
		return nil, grpcError("create order", err)
	}
	return toGraphQLOrder(*o), nil
}

func (r *mutationResolver) RequestProductImageUpload(ctx context.Context, input ImageUploadInput) (*ImageUpload, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	form, err := r.server.catalogClient.RequestImageUpload(ctx, input.ProductID, input.ContentType)
	if err != nil {
		return nil, grpcError("request product image upload", err)
	}
	// Sorted so that responses are stable; S3 accepts the fields in any order
	names := make([]string, 0, len(form.Fields))
	for name := range form.Fields {
		names = append(names, name)
	}
	sort.Strings(names)
	fields := make([]*FormField, 0, len(names))
	for _, name := range names {
		fields = append(fields, &FormField{Name: name, Value: form.Fields[name]})
	}
	return &ImageUpload{
		URL:       form.URL,
		Fields:    fields,
		Key:       form.Key,
		MaxBytes:  int(form.MaxBytes),
		ExpiresAt: form.ExpiresAt,
	}, nil
}

func (r *mutationResolver) ConfirmProductImageUpload(ctx context.Context, input ProductImageInput) (*Product, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	p, err := r.server.catalogClient.ConfirmImageUpload(ctx, input.ProductID, input.Key)
	if err != nil {
		return nil, grpcError("confirm product image upload", err)
	}
	return toGraphQLProduct(*p), nil
}

func (r *mutationResolver) RemoveProductImage(ctx context.Context, input ProductImageInput) (*Product, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	p, err := r.server.catalogClient.RemoveProductImage(ctx, input.ProductID, input.Key)
	if err != nil {
		return nil, grpcError("remove product image", err)
	}
	return toGraphQLProduct(*p), nil
}
