package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/99designs/gqlgen/client"
	"github.com/amir1226/mini-ecommerce/account"
	accountpb "github.com/amir1226/mini-ecommerce/account/pb"
	catalogpb "github.com/amir1226/mini-ecommerce/catalog/pb"
	orderpb "github.com/amir1226/mini-ecommerce/order/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// These tests run GraphQL queries against the real gateway, whose gRPC clients
// point to fake account, catalog and order servers.

type fakeAccounts struct {
	accountpb.UnimplementedAccountServiceServer
	mu       sync.Mutex
	accounts []*accountpb.Account
	lastReq  *accountpb.GetAccountsRequest

	registerReqs []*accountpb.RegisterRequest
}

func (s *fakeAccounts) GetAccount(ctx context.Context, r *accountpb.GetAccountRequest) (*accountpb.GetAccountResponse, error) {
	for _, a := range s.accounts {
		if a.Id == r.Id {
			return &accountpb.GetAccountResponse{Account: a}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "account not found")
}

func (s *fakeAccounts) GetAccounts(ctx context.Context, r *accountpb.GetAccountsRequest) (*accountpb.GetAccountsResponse, error) {
	s.mu.Lock()
	s.lastReq = r
	s.mu.Unlock()
	out := []*accountpb.GetAccountResponse{}
	for i := int(r.Skip); i < len(s.accounts) && i < int(r.Skip+r.Take); i++ {
		out = append(out, &accountpb.GetAccountResponse{Account: s.accounts[i]})
	}
	return &accountpb.GetAccountsResponse{Accounts: out, Total: int32(len(s.accounts))}, nil
}

func (s *fakeAccounts) Register(ctx context.Context, r *accountpb.RegisterRequest) (*accountpb.AuthResponse, error) {
	s.mu.Lock()
	s.registerReqs = append(s.registerReqs, r)
	s.mu.Unlock()
	if r.Name == "" {
		return nil, status.Error(codes.InvalidArgument, "account name must be between 1 and 24 characters")
	}
	if r.Email == "taken@example.com" {
		return nil, status.Error(codes.AlreadyExists, "email already registered")
	}
	return &accountpb.AuthResponse{
		Account:   &accountpb.Account{Id: "new", Name: r.Name, Email: r.Email, Role: "customer"},
		Token:     "token-new",
		ExpiresAt: 1795400000,
	}, nil
}

func (s *fakeAccounts) Login(ctx context.Context, r *accountpb.LoginRequest) (*accountpb.AuthResponse, error) {
	for _, a := range s.accounts {
		if a.Email == r.Email && r.Password == "right password" {
			return &accountpb.AuthResponse{Account: a, Token: "token-" + a.Id, ExpiresAt: 1795400000}, nil
		}
	}
	return nil, status.Error(codes.Unauthenticated, "invalid email or password")
}

type fakeCatalog struct {
	catalogpb.UnimplementedCatalogServiceServer
	mu       sync.Mutex
	products []*catalogpb.Product
	err      error
	lastReq  *catalogpb.GetProductsRequest

	imageErr   error
	imageCalls []string
}

func (s *fakeCatalog) GetProduct(ctx context.Context, r *catalogpb.GetProductRequest) (*catalogpb.GetProductResponse, error) {
	for _, p := range s.products {
		if p.Id == r.Id {
			return &catalogpb.GetProductResponse{Product: p}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "entity not found")
}

func (s *fakeCatalog) GetProducts(ctx context.Context, r *catalogpb.GetProductsRequest) (*catalogpb.GetProductsResponse, error) {
	s.mu.Lock()
	s.lastReq = r
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	out := []*catalogpb.GetProductResponse{}
	for i := int(r.Skip); i < len(s.products) && i < int(r.Skip+r.Take); i++ {
		out = append(out, &catalogpb.GetProductResponse{Product: s.products[i]})
	}
	return &catalogpb.GetProductsResponse{Products: out, Total: int32(len(s.products))}, nil
}

type fakeOrders struct {
	orderpb.UnimplementedOrderServiceServer
	mu       sync.Mutex
	orders   map[string][]*orderpb.Order
	postReqs []*orderpb.PostOrderRequest
	getCalls int
}

func (s *fakeOrders) PostOrder(ctx context.Context, r *orderpb.PostOrderRequest) (*orderpb.PostOrderResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.postReqs = append(s.postReqs, r)
	if r.AccountId == "missing" {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	products := []*orderpb.OrderedProduct{}
	for _, p := range r.Products {
		products = append(products, &orderpb.OrderedProduct{Id: p.ProductId, Name: "P", Price: 10, Quantity: p.Quantity})
	}
	return &orderpb.PostOrderResponse{Order: &orderpb.Order{Id: "o1", CreatedAt: 1795400000, AccountId: r.AccountId, TotalPrice: 10, Products: products}}, nil
}

func (s *fakeOrders) GetOrdersForAccount(ctx context.Context, r *orderpb.GetOrdersForAccountRequest) (*orderpb.GetOrdersForAccountResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getCalls++
	return &orderpb.GetOrdersForAccountResponse{Orders: s.orders[r.AccountId]}, nil
}

type gatewayEnv struct {
	// gql sends requests without a token; customer and admin send them with the
	// token of account "a1" (customer) and "admin-1" (admin)
	gql      *client.Client
	customer *client.Client
	admin    *client.Client
	tokens   *account.Tokens
	handler  http.Handler
	accounts *fakeAccounts
	catalog  *fakeCatalog
	orders   *fakeOrders
}

func startFake(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	register(s)
	go s.Serve(lis)
	t.Cleanup(s.Stop)
	return lis.Addr().String()
}

func newGatewayEnv(t *testing.T) *gatewayEnv {
	t.Helper()
	env := &gatewayEnv{
		accounts: &fakeAccounts{},
		catalog:  &fakeCatalog{},
		orders:   &fakeOrders{orders: map[string][]*orderpb.Order{}},
	}
	accAddr := startFake(t, func(s *grpc.Server) { accountpb.RegisterAccountServiceServer(s, env.accounts) })
	catAddr := startFake(t, func(s *grpc.Server) { catalogpb.RegisterCatalogServiceServer(s, env.catalog) })
	ordAddr := startFake(t, func(s *grpc.Server) { orderpb.RegisterOrderServiceServer(s, env.orders) })

	tokens, err := account.NewTokens(testSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	env.tokens = tokens
	server, err := NewGraphQLServer(accAddr, catAddr, ordAddr, tokens)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	env.handler = server.Handler()
	env.gql = client.New(env.handler)
	env.customer = env.client(t, "a1", account.RoleCustomer)
	env.admin = env.client(t, "admin-1", account.RoleAdmin)
	return env
}

// client returns a client that sends a valid token for the account
func (e *gatewayEnv) client(t *testing.T, accountID, role string) *client.Client {
	t.Helper()
	return client.New(e.handler, e.as(t, accountID, role))
}

const testSecret = "a-test-secret-that-is-long-enough-for-hs256"

// as returns a client option that sends a valid token for the account
func (e *gatewayEnv) as(t *testing.T, accountID, role string) client.Option {
	t.Helper()
	token, _, err := e.tokens.Issue(account.Account{ID: accountID, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	return client.AddHeader("Authorization", "Bearer "+token)
}

func (e *gatewayEnv) addProducts(names ...string) {
	for _, n := range names {
		e.catalog.products = append(e.catalog.products, &catalogpb.Product{Id: "id-" + n, Name: n, Price: 1})
	}
}

type productPage struct {
	Products struct {
		Total   int
		Skip    int
		Take    int
		HasMore bool
		Items   []struct{ ID, Name string }
	}
}

func TestProductsPagination(t *testing.T) {
	env := newGatewayEnv(t)
	env.addProducts("a", "b", "c", "d", "e")

	tests := []struct {
		name       string
		pagination string
		wantItems  int
		wantSkip   int
		wantTake   int
		wantMore   bool
	}{
		{"no pagination uses the default page", "", 5, 0, 100, false},
		{"first page", "(pagination: {skip: 0, take: 2})", 2, 0, 2, true},
		{"last page", "(pagination: {skip: 4, take: 2})", 1, 4, 2, false},
		{"page ending exactly at the total", "(pagination: {skip: 3, take: 2})", 2, 3, 2, false},
		{"skip beyond the total", "(pagination: {skip: 50, take: 2})", 0, 50, 2, false},
		{"negative values are normalized", "(pagination: {skip: -3, take: -1})", 5, 0, 100, false},
		{"take above the maximum is reported as capped", "(pagination: {take: 1000})", 5, 0, 100, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resp productPage
			env.gql.MustPost(`{ products`+tt.pagination+` { total skip take hasMore items { id name } } }`, &resp)

			p := resp.Products
			if p.Total != 5 || len(p.Items) != tt.wantItems || p.Skip != tt.wantSkip || p.Take != tt.wantTake || p.HasMore != tt.wantMore {
				t.Errorf("got total=%d items=%d skip=%d take=%d hasMore=%v, want total=5 items=%d skip=%d take=%d hasMore=%v",
					p.Total, len(p.Items), p.Skip, p.Take, p.HasMore, tt.wantItems, tt.wantSkip, tt.wantTake, tt.wantMore)
			}
			// What the gateway reports must be what it asked the catalog for
			if env.catalog.lastReq.Skip != uint64(tt.wantSkip) || env.catalog.lastReq.Take != uint64(tt.wantTake) {
				t.Errorf("catalog got skip=%d take=%d", env.catalog.lastReq.Skip, env.catalog.lastReq.Take)
			}
		})
	}
}

func TestProductsByIDAndQuery(t *testing.T) {
	env := newGatewayEnv(t)
	env.addProducts("mouse")

	t.Run("by id", func(t *testing.T) {
		var resp productPage
		env.gql.MustPost(`{ products(id: "id-mouse") { total hasMore items { name } } }`, &resp)
		if resp.Products.Total != 1 || resp.Products.HasMore || resp.Products.Items[0].Name != "mouse" {
			t.Errorf("got %+v", resp.Products)
		}
	})
	t.Run("missing id returns a not found error", func(t *testing.T) {
		var resp productPage
		err := env.gql.Post(`{ products(id: "nope") { total } }`, &resp)
		if err == nil || !strings.Contains(err.Error(), "entity not found") {
			t.Fatalf("error = %v, want entity not found", err)
		}
	})
	t.Run("id takes precedence over query", func(t *testing.T) {
		env.catalog.lastReq = nil
		var resp productPage
		env.gql.MustPost(`{ products(id: "id-mouse", query: "teclado") { items { name } } }`, &resp)
		if env.catalog.lastReq != nil {
			t.Error("a search was made although an id was given")
		}
	})
	t.Run("query is passed to the catalog", func(t *testing.T) {
		var resp productPage
		env.gql.MustPost(`{ products(query: "inalámbrico") { total } }`, &resp)
		if env.catalog.lastReq.Query != "inalámbrico" {
			t.Errorf("catalog query = %q", env.catalog.lastReq.Query)
		}
	})
	t.Run("internal errors are hidden", func(t *testing.T) {
		env.catalog.err = status.Error(codes.Internal, "elasticsearch: cluster_block_exception")
		defer func() { env.catalog.err = nil }()
		var resp productPage
		err := env.gql.Post(`{ products { total } }`, &resp)
		if err == nil || strings.Contains(err.Error(), "elasticsearch") || !strings.Contains(err.Error(), "internal error") {
			t.Fatalf("error = %v, want a generic internal error", err)
		}
	})
}

func TestAccountsWithOrders(t *testing.T) {
	env := newGatewayEnv(t)
	env.accounts.accounts = []*accountpb.Account{{Id: "a1", Name: "Ana"}, {Id: "a2", Name: "Carlos"}}
	env.orders.orders["a1"] = []*orderpb.Order{{
		Id: "o1", CreatedAt: 1795400000, TotalPrice: 0.3,
		Products: []*orderpb.OrderedProduct{{Id: "p", Name: "Clip", Price: 0.1, Quantity: 3}},
	}}

	var resp struct {
		Accounts struct {
			Total int
			Items []struct {
				Name   string
				Orders []struct {
					CreatedAt  string
					TotalPrice float64
					Products   []struct{ Quantity int }
				}
			}
		}
	}
	env.admin.MustPost(`{ accounts { total items { name orders { createdAt totalPrice products { quantity } } } } }`, &resp)

	items := resp.Accounts.Items
	if resp.Accounts.Total != 2 || len(items) != 2 {
		t.Fatalf("got %+v", resp.Accounts)
	}
	if len(items[0].Orders) != 1 || items[0].Orders[0].TotalPrice != 0.3 || items[0].Orders[0].Products[0].Quantity != 3 {
		t.Errorf("Ana's orders = %+v", items[0].Orders)
	}
	// 1795400000 is 2026-11-23 02:13:20 UTC; the gateway must not convert it to local time
	if items[0].Orders[0].CreatedAt != "2026-11-23T02:13:20Z" {
		t.Errorf("createdAt = %q, want RFC 3339 in UTC", items[0].Orders[0].CreatedAt)
	}
	// An account without orders must give [] (the field is non-null)
	if items[1].Orders == nil || len(items[1].Orders) != 0 {
		t.Errorf("Carlos' orders = %#v, want []", items[1].Orders)
	}

	t.Run("orders are not fetched when not requested", func(t *testing.T) {
		env.orders.getCalls = 0
		var r struct {
			Accounts struct {
				Total int
				Items []struct{ Name string }
			}
		}
		env.admin.MustPost(`{ accounts { total items { name } } }`, &r)
		if env.orders.getCalls != 0 {
			t.Errorf("order service called %d times", env.orders.getCalls)
		}
	})

	t.Run("missing account id", func(t *testing.T) {
		var r struct{ Accounts struct{ Total int } }
		err := env.admin.Post(`{ accounts(id: "zzz") { total } }`, &r)
		if err == nil || !strings.Contains(err.Error(), "account not found") {
			t.Fatalf("error = %v, want account not found", err)
		}
	})
}

func TestMutations(t *testing.T) {
	env := newGatewayEnv(t)

	for _, qty := range []int{0, -1} {
		t.Run(fmt.Sprintf("create order rejects quantity %d before calling the order service", qty), func(t *testing.T) {
			env.orders.postReqs = nil
			var r struct{ CreateOrder struct{ ID string } }
			err := env.customer.Post(`mutation($q: Int!) { createOrder(input: {products: [{id: "p", quantity: $q}]}) { id } }`,
				&r, client.Var("q", qty))
			if err == nil || !strings.Contains(err.Error(), "quantity must be greater than 0") {
				t.Fatalf("error = %v", err)
			}
			if len(env.orders.postReqs) != 0 {
				t.Error("invalid order reached the order service")
			}
		})
	}

	t.Run("create order passes ids and quantities", func(t *testing.T) {
		env.orders.postReqs = nil
		var r struct {
			CreateOrder struct {
				ID       string
				Products []struct {
					ID       string
					Quantity int
				}
			}
		}
		env.customer.MustPost(`mutation { createOrder(input: {products: [{id: "p1", quantity: 2}, {id: "p2", quantity: 1}]}) { id products { id quantity } } }`, &r)

		req := env.orders.postReqs[0]
		if req.AccountId != "a1" || len(req.Products) != 2 || req.Products[0].Quantity != 2 || req.Products[1].ProductId != "p2" {
			t.Errorf("order service got %+v", req)
		}
		if len(r.CreateOrder.Products) != 2 {
			t.Errorf("response = %+v", r.CreateOrder)
		}
	})

	t.Run("create order for an account that no longer exists", func(t *testing.T) {
		var r struct{ CreateOrder struct{ ID string } }
		// A valid token whose account was deleted after logging in
		err := env.client(t, "missing", account.RoleCustomer).Post(`mutation { createOrder(input: {products: [{id: "p", quantity: 1}]}) { id } }`, &r)
		if err == nil || !strings.Contains(err.Error(), "account not found") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("create order with an empty product list reaches the order service", func(t *testing.T) {
		// The gateway does not duplicate this rule; the order service rejects it (tested there)
		env.orders.postReqs = nil
		var r struct{ CreateOrder struct{ ID string } }
		_ = env.customer.Post(`mutation { createOrder(input: {products: []}) { id } }`, &r)
		if len(env.orders.postReqs) != 1 {
			t.Errorf("order service calls = %d, want 1", len(env.orders.postReqs))
		}
	})
}
