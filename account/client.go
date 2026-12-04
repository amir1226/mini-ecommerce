package account

import (
	"context"
	"time"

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

func (c *Client) Register(ctx context.Context, name, email, password string) (*Session, error) {
	r, err := c.service.Register(ctx, &pb.RegisterRequest{Name: name, Email: email, Password: password})
	if err != nil {
		return nil, err
	}
	return fromProtoSession(r), nil
}

func (c *Client) Login(ctx context.Context, email, password string) (*Session, error) {
	r, err := c.service.Login(ctx, &pb.LoginRequest{Email: email, Password: password})
	if err != nil {
		return nil, err
	}
	return fromProtoSession(r), nil
}

func (c *Client) GetAccount(ctx context.Context, id string) (*Account, error) {
	r, err := c.service.GetAccount(
		ctx,
		&pb.GetAccountRequest{Id: id},
	)
	if err != nil {
		return nil, err
	}
	acc := fromProtoAccount(r.GetAccount())
	return &acc, nil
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
		acc := fromProtoAccount(a.GetAccount())
		accounts[i] = &acc
	}
	return accounts, int(r.GetTotal()), nil
}

func fromProtoAccount(a *pb.Account) Account {
	return Account{ID: a.GetId(), Name: a.GetName(), Email: a.GetEmail(), Role: a.GetRole()}
}

func fromProtoSession(r *pb.AuthResponse) *Session {
	return &Session{
		Account:   fromProtoAccount(r.GetAccount()),
		Token:     r.GetToken(),
		ExpiresAt: time.Unix(r.GetExpiresAt(), 0).UTC(),
	}
}
