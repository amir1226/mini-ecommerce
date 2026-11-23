package account

import (
	"context"

	"github.com/amir1226/mini-ecommerce/account/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Client struct {
	conn    *grpc.ClientConn
	service pb.AccountServiceClient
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
		service: pb.NewAccountServiceClient(conn),
	}, nil
}

func (c *Client) Close() {
	c.conn.Close()
}

func (c *Client) PostAccount(ctx context.Context, name string) (*Account, error) {
	r, err := c.service.PostAccount(
		ctx,
		&pb.PostAccountRequest{Name: name},
	)
	if err != nil {
		return nil, err
	}
	return &Account{ID: r.GetAccount().GetId(), Name: r.GetAccount().GetName()}, nil
}

func (c *Client) GetAccount(ctx context.Context, id string) (*Account, error) {
	r, err := c.service.GetAccount(
		ctx,
		&pb.GetAccountRequest{Id: id},
	)
	if err != nil {
		return nil, err
	}
	return &Account{ID: r.GetAccount().GetId(), Name: r.GetAccount().GetName()}, nil
}

func (c *Client) GetAccounts(ctx context.Context, skip uint32, take uint32) ([]*Account, int, error) {
	r, err := c.service.GetAccounts(
		ctx,
		&pb.GetAccountsRequest{
			Skip: skip,
			Take: take,
		},
	)
	if err != nil {
		return nil, 0, err
	}
	accounts := make([]*Account, len(r.Accounts))
	for i, a := range r.Accounts {
		accounts[i] = &Account{ID: a.GetAccount().GetId(), Name: a.GetAccount().GetName()}
	}
	return accounts, int(r.GetTotal()), nil
}
