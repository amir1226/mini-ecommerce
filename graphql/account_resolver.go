package main

import "context"

type accountResolver struct {
	server *Server
}

// Orders is resolved only when the client asks for the field
func (r *accountResolver) Orders(ctx context.Context, obj *Account) ([]*Order, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	orderList, err := r.server.orderClient.GetOrdersForAccount(ctx, obj.ID)
	if err != nil {
		return nil, grpcError("get orders", err)
	}

	orders := make([]*Order, 0, len(orderList))
	for _, o := range orderList {
		orders = append(orders, toGraphQLOrder(o))
	}
	return orders, nil
}
