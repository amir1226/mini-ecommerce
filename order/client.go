package order

import (
	"context"
	"time"

	"github.com/amir1226/mini-ecommerce/order/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Client struct {
	conn    *grpc.ClientConn
	service pb.OrderServiceClient
}

func NewClient(url string) (*Client, error) {
	conn, err := grpc.NewClient(
		url,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		// Skip the DNS TXT lookup for a service config: we don't use it, and inside
		// Docker it is forwarded to the host DNS, adding seconds to the first call
		grpc.WithDisableServiceConfig(),
	)
	if err != nil {
		return nil, err
	}
	return &Client{
		conn:    conn,
		service: pb.NewOrderServiceClient(conn),
	}, nil
}

func (c *Client) Close() {
	c.conn.Close()
}

func (c *Client) PostOrder(ctx context.Context, accountID string, products []OrderedProduct) (*Order, error) {
	protoProducts := make([]*pb.PostOrderRequest_OrderProduct, 0, len(products))
	for _, p := range products {
		protoProducts = append(protoProducts, &pb.PostOrderRequest_OrderProduct{
			ProductId: p.ID,
			Quantity:  p.Quantity,
		})
	}

	r, err := c.service.PostOrder(
		ctx,
		&pb.PostOrderRequest{
			AccountId: accountID,
			Products:  protoProducts,
		},
	)
	if err != nil {
		return nil, err
	}

	o := fromProtoOrder(r.GetOrder())
	return &o, nil
}

func (c *Client) GetOrdersForAccount(ctx context.Context, accountID string) ([]Order, error) {
	r, err := c.service.GetOrdersForAccount(
		ctx,
		&pb.GetOrdersForAccountRequest{AccountId: accountID},
	)
	if err != nil {
		return nil, err
	}

	orders := make([]Order, 0, len(r.Orders))
	for _, o := range r.Orders {
		orders = append(orders, fromProtoOrder(o))
	}
	return orders, nil
}

func fromProtoOrder(o *pb.Order) Order {
	products := make([]OrderedProduct, 0, len(o.GetProducts()))
	for _, p := range o.GetProducts() {
		products = append(products, OrderedProduct{
			ID:          p.GetId(),
			Name:        p.GetName(),
			Description: p.GetDescription(),
			Price:       p.GetPrice(),
			Quantity:    p.GetQuantity(),
		})
	}
	return Order{
		ID:         o.GetId(),
		CreatedAt:  time.Unix(o.GetCreatedAt(), 0).UTC(),
		AccountID:  o.GetAccountId(),
		TotalPrice: o.GetTotalPrice(),
		Products:   products,
	}
}
