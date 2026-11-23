package catalog

import (
	"context"

	"github.com/amir1226/mini-ecommerce/catalog/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Client struct {
	conn    *grpc.ClientConn
	service pb.CatalogServiceClient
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
		service: pb.NewCatalogServiceClient(conn),
	}, nil
}

func (c *Client) Close() {
	c.conn.Close()
}

func (c *Client) PostProduct(ctx context.Context, name string, description string, price float64) (*Product, error) {
	r, err := c.service.PostProduct(
		ctx,
		&pb.PostProductRequest{
			Name:        name,
			Description: description,
			Price:       price,
		},
	)
	if err != nil {
		return nil, err
	}
	return &Product{
		ID:          r.GetProduct().GetId(),
		Name:        r.GetProduct().GetName(),
		Description: r.GetProduct().GetDescription(),
		Price:       r.GetProduct().GetPrice(),
	}, nil
}

func (c *Client) GetProduct(ctx context.Context, id string) (*Product, error) {
	r, err := c.service.GetProduct(
		ctx,
		&pb.GetProductRequest{Id: id},
	)
	if err != nil {
		return nil, err
	}
	return &Product{
		ID:          r.GetProduct().GetId(),
		Name:        r.GetProduct().GetName(),
		Description: r.GetProduct().GetDescription(),
		Price:       r.GetProduct().GetPrice(),
	}, nil
}

func (c *Client) GetProducts(
	ctx context.Context,
	ids []string,
	query string,
	skip uint64,
	take uint64,
) ([]Product, int, error) {
	r, err := c.service.GetProducts(
		ctx,
		&pb.GetProductsRequest{
			Ids:   ids,
			Skip:  skip,
			Take:  take,
			Query: query,
		},
	)
	if err != nil {
		return nil, 0, err
	}

	products := make([]Product, len(r.Products))
	for i, p := range r.Products {
		products[i] = Product{
			ID:          p.GetProduct().GetId(),
			Name:        p.GetProduct().GetName(),
			Description: p.GetProduct().GetDescription(),
			Price:       p.GetProduct().GetPrice(),
		}
	}
	return products, int(r.GetTotal()), nil
}
