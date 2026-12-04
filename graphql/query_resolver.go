package main

import (
	"context"
)

type queryResolver struct {
	server *Server
}

func (r *queryResolver) Me(ctx context.Context) (*Account, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	acc, err := r.server.accountClient.GetAccount(ctx, user.AccountID)
	if err != nil {
		return nil, grpcError("get account", err)
	}
	return toGraphQLAccount(*acc), nil
}

func (r *queryResolver) Accounts(ctx context.Context, pagination *PaginationInput, id *string) (*AccountPage, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	// Get a single account by ID
	if id != nil {
		acc, err := r.server.accountClient.GetAccount(ctx, *id)
		if err != nil {
			return nil, grpcError("get account", err)
		}
		return &AccountPage{
			Items: []*Account{toGraphQLAccount(*acc)},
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
		accounts = append(accounts, toGraphQLAccount(*a))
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
			Items: []*Product{toGraphQLProduct(*p)},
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
		products = append(products, toGraphQLProduct(p))
	}
	return &ProductPage{
		Items:   products,
		Total:   total,
		Skip:    int(skip),
		Take:    int(take),
		HasMore: hasMore(skip, len(products), total),
	}, nil
}
