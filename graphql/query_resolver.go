package main

import "context"

type queryResolver struct {
	server *Server
}

func (r *queryResolver) Accounts(ctx context.Context, pagination *PaginationInput, id *string) ([]*Account, error) {
	panic("not implemented")
}

func (r *queryResolver) Products(ctx context.Context, pagination *PaginationInput, id *string, category *string) ([]*Product, error) {
	panic("not implemented")
}
