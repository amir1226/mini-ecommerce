package main

import (
	"context"
	"errors"

	"github.com/amir1226/mini-ecommerce/order"
)

type mutationResolver struct {
	server *Server
}

func (r *mutationResolver) CreateAccount(ctx context.Context, input AccountInput) (*Account, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	acc, err := r.server.accountClient.PostAccount(ctx, input.Name)
	if err != nil {
		return nil, grpcError("create account", err)
	}
	return &Account{ID: acc.ID, Name: acc.Name}, nil
}

func (r *mutationResolver) CreateProduct(ctx context.Context, input ProductInput) (*Product, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	p, err := r.server.catalogClient.PostProduct(ctx, input.Name, input.Description, input.Price)
	if err != nil {
		return nil, grpcError("create product", err)
	}
	return &Product{ID: p.ID, Name: p.Name, Description: p.Description, Price: p.Price}, nil
}

func (r *mutationResolver) CreateOrder(ctx context.Context, input OrderInput) (*Order, error) {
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

	o, err := r.server.orderClient.PostOrder(ctx, input.AccountID, products)
	if err != nil {
		return nil, grpcError("create order", err)
	}
	return toGraphQLOrder(*o), nil
}
