package main

import (
	"context"
)

type queryResolver struct {
	server *Server
}

func (r *queryResolver) Accounts(ctx context.Context, pagination *PaginationInput, id *string) (*AccountPage, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	// Get a single account by ID
	if id != nil {
		acc, err := r.server.accountClient.GetAccount(ctx, *id)
		if err != nil {
			return nil, grpcError("get account", err)
		}
		return &AccountPage{
			Items: []*Account{{ID: acc.ID, Name: acc.Name}},
			Total: 1,
			Take:  1,
		}, nil
	}

	skip, take := paginationValues(pagination)
	accountList, total, err := r.server.accountClient.GetAccounts(ctx, uint32(skip), uint32(take))
	if err != nil {
		return nil, grpcError("list accounts", err)
	}

	accounts := make([]*Account, 0, len(accountList))
	for _, a := range accountList {
		accounts = append(accounts, &Account{ID: a.ID, Name: a.Name})
	}
	return &AccountPage{
		Items:   accounts,
		Total:   total,
		Skip:    int(skip),
		Take:    int(take),
		HasMore: hasMore(skip, len(accounts), total),
	}, nil
}

func (r *queryResolver) Products(ctx context.Context, pagination *PaginationInput, query *string, id *string) (*ProductPage, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	// Get a single product by ID
	if id != nil {
		p, err := r.server.catalogClient.GetProduct(ctx, *id)
		if err != nil {
			return nil, grpcError("get product", err)
		}
		return &ProductPage{
			Items: []*Product{{ID: p.ID, Name: p.Name, Description: p.Description, Price: p.Price}},
			Total: 1,
			Take:  1,
		}, nil
	}

	// Full-text search when a query is given, otherwise list all products
	q := ""
	if query != nil {
		q = *query
	}
	skip, take := paginationValues(pagination)
	productList, total, err := r.server.catalogClient.GetProducts(ctx, nil, q, skip, take)
	if err != nil {
		return nil, grpcError("list products", err)
	}

	products := make([]*Product, 0, len(productList))
	for _, p := range productList {
		products = append(products, &Product{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Price:       p.Price,
		})
	}
	return &ProductPage{
		Items:   products,
		Total:   total,
		Skip:    int(skip),
		Take:    int(take),
		HasMore: hasMore(skip, len(products), total),
	}, nil
}
