package catalog

import (
	"context"
	"time"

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
	p := fromProtoProduct(r.GetProduct())
	return &p, nil
}

func (c *Client) GetProduct(ctx context.Context, id string) (*Product, error) {
	r, err := c.service.GetProduct(
		ctx,
		&pb.GetProductRequest{Id: id},
	)
	if err != nil {
		return nil, err
	}
	p := fromProtoProduct(r.GetProduct())
	return &p, nil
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
		products[i] = fromProtoProduct(p.GetProduct())
	}
	return products, int(r.GetTotal()), nil
}

func (c *Client) RequestImageUpload(ctx context.Context, productID string, contentType string) (*UploadForm, error) {
	r, err := c.service.RequestImageUpload(ctx, &pb.RequestImageUploadRequest{ProductId: productID, ContentType: contentType})
	if err != nil {
		return nil, err
	}
	return &UploadForm{
		URL:       r.GetUrl(),
		Fields:    r.GetFields(),
		Key:       r.GetKey(),
		MaxBytes:  r.GetMaxBytes(),
		ExpiresAt: time.Unix(r.GetExpiresAt(), 0).UTC(),
	}, nil
}

func (c *Client) ConfirmImageUpload(ctx context.Context, productID string, key string) (*Product, error) {
	r, err := c.service.ConfirmImageUpload(ctx, &pb.ConfirmImageUploadRequest{ProductId: productID, Key: key})
	if err != nil {
		return nil, err
	}
	p := fromProtoProduct(r.GetProduct())
	return &p, nil
}

func (c *Client) RemoveProductImage(ctx context.Context, productID string, key string) (*Product, error) {
	r, err := c.service.RemoveProductImage(ctx, &pb.RemoveProductImageRequest{ProductId: productID, Key: key})
	if err != nil {
		return nil, err
	}
	p := fromProtoProduct(r.GetProduct())
	return &p, nil
}

func fromProtoProduct(p *pb.Product) Product {
	images := make([]Image, len(p.GetImages()))
	for i, img := range p.GetImages() {
		images[i] = Image{Key: img.GetKey(), URL: img.GetUrl()}
	}
	return Product{
		ID:          p.GetId(),
		Name:        p.GetName(),
		Description: p.GetDescription(),
		Price:       p.GetPrice(),
		Images:      images,
	}
}
