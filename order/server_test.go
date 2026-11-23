package order

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/amir1226/mini-ecommerce/account"
	accountpb "github.com/amir1226/mini-ecommerce/account/pb"
	"github.com/amir1226/mini-ecommerce/catalog"
	catalogpb "github.com/amir1226/mini-ecommerce/catalog/pb"
	"github.com/amir1226/mini-ecommerce/order/pb"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// The order server talks to account and catalog over gRPC. These tests run fake
// account and catalog gRPC servers, so the real clients, the real order server and
// the error mapping between services are all exercised.

type fakeAccountServer struct {
	accountpb.UnimplementedAccountServiceServer
	mu       sync.Mutex
	accounts map[string]bool
	err      error // returned by every call when set
	calls    int
}

func (s *fakeAccountServer) GetAccount(ctx context.Context, r *accountpb.GetAccountRequest) (*accountpb.GetAccountResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	if !s.accounts[r.Id] {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &accountpb.GetAccountResponse{Account: &accountpb.Account{Id: r.Id, Name: "Ana"}}, nil
}

type fakeCatalogServer struct {
	catalogpb.UnimplementedCatalogServiceServer
	mu       sync.Mutex
	products map[string]*catalogpb.Product
	err      error
	requests [][]string // ids of every GetProducts call
}

func (s *fakeCatalogServer) GetProducts(ctx context.Context, r *catalogpb.GetProductsRequest) (*catalogpb.GetProductsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Ids)
	if s.err != nil {
		return nil, s.err
	}
	out := []*catalogpb.GetProductResponse{}
	// Like Elasticsearch mget: one entry per requested id that exists
	for _, id := range r.Ids {
		if p, ok := s.products[id]; ok {
			out = append(out, &catalogpb.GetProductResponse{Product: p})
		}
	}
	return &catalogpb.GetProductsResponse{Products: out, Total: int32(len(out))}, nil
}

type testEnv struct {
	client  pb.OrderServiceClient
	repo    *fakeRepository
	account *fakeAccountServer
	catalog *fakeCatalogServer
	// accountAddr is the address of the fake account server
	accountAddr string
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return lis
}

func serve(t *testing.T, lis net.Listener, register func(*grpc.Server)) {
	t.Helper()
	s := grpc.NewServer()
	register(s)
	go s.Serve(lis)
	t.Cleanup(s.Stop)
}

// newTestEnv starts fake account and catalog servers and the real order server
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	env := &testEnv{
		repo:    &fakeRepository{},
		account: &fakeAccountServer{accounts: map[string]bool{}},
		catalog: &fakeCatalogServer{products: map[string]*catalogpb.Product{}},
	}

	accLis := listen(t)
	env.accountAddr = accLis.Addr().String()
	serve(t, accLis, func(s *grpc.Server) { accountpb.RegisterAccountServiceServer(s, env.account) })
	catLis := listen(t)
	serve(t, catLis, func(s *grpc.Server) { catalogpb.RegisterCatalogServiceServer(s, env.catalog) })

	env.client = startOrderServer(t, env.repo, env.accountAddr, catLis.Addr().String())
	return env
}

func startOrderServer(t *testing.T, repo Repository, accountAddr, catalogAddr string) pb.OrderServiceClient {
	t.Helper()
	accountClient, err := account.NewClient(accountAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(accountClient.Close)
	catalogClient, err := catalog.NewClient(catalogAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(catalogClient.Close)

	lis := listen(t)
	serve(t, lis, func(s *grpc.Server) {
		pb.RegisterOrderServiceServer(s, &grpcServer{
			service:       NewService(repo),
			accountClient: accountClient,
			catalogClient: catalogClient,
		})
	})

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return pb.NewOrderServiceClient(conn)
}

func (e *testEnv) addAccount() string {
	id := uuid.NewString()
	e.account.accounts[id] = true
	return id
}

func (e *testEnv) addProduct(name string, price float64) string {
	id := uuid.NewString()
	e.catalog.products[id] = &catalogpb.Product{Id: id, Name: name, Description: name + " desc", Price: price}
	return id
}

func item(id string, qty uint32) *pb.PostOrderRequest_OrderProduct {
	return &pb.PostOrderRequest_OrderProduct{ProductId: id, Quantity: qty}
}

func TestPostOrderUsesCatalogPrices(t *testing.T) {
	env := newTestEnv(t)
	acc := env.addAccount()
	keyboard := env.addProduct("Teclado", 50.5)
	mouse := env.addProduct("Mouse", 20)

	res, err := env.client.PostOrder(context.Background(), &pb.PostOrderRequest{
		AccountId: acc,
		Products:  []*pb.PostOrderRequest_OrderProduct{item(keyboard, 2), item(mouse, 1)},
	})

	if err != nil {
		t.Fatal(err)
	}
	o := res.Order
	if o.TotalPrice != 121 || o.AccountId != acc || len(o.Products) != 2 {
		t.Fatalf("order = %+v", o)
	}
	for _, p := range o.Products {
		if p.Name == "" || p.Description == "" || p.Price == 0 {
			t.Errorf("product %+v is missing catalog data", p)
		}
	}
}

func TestPostOrderMergesRepeatedProducts(t *testing.T) {
	env := newTestEnv(t)
	acc := env.addAccount()
	mouse := env.addProduct("Mouse", 20)

	// Before the fix this failed with "duplicate key value violates unique constraint"
	res, err := env.client.PostOrder(context.Background(), &pb.PostOrderRequest{
		AccountId: acc,
		Products:  []*pb.PostOrderRequest_OrderProduct{item(mouse, 1), item(mouse, 2)},
	})

	if err != nil {
		t.Fatal(err)
	}
	if len(res.Order.Products) != 1 || res.Order.Products[0].Quantity != 3 || res.Order.TotalPrice != 60 {
		t.Fatalf("order = %+v, want one line with quantity 3 and total 60", res.Order)
	}
	if got := env.catalog.requests[0]; len(got) != 1 {
		t.Errorf("catalog asked for ids %v, want each id once", got)
	}
}

func TestPostOrderSkipsUnknownProducts(t *testing.T) {
	env := newTestEnv(t)
	acc := env.addAccount()
	mouse := env.addProduct("Mouse", 20)

	res, err := env.client.PostOrder(context.Background(), &pb.PostOrderRequest{
		AccountId: acc,
		Products:  []*pb.PostOrderRequest_OrderProduct{item(mouse, 1), item(uuid.NewString(), 5)},
	})

	if err != nil {
		t.Fatal(err)
	}
	if len(res.Order.Products) != 1 || res.Order.TotalPrice != 20 {
		t.Fatalf("order = %+v, want only the known product", res.Order)
	}
}

func TestPostOrderErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *testEnv) *pb.PostOrderRequest
		want  codes.Code
		// noCalls means the request must be rejected before calling other services
		noCalls bool
	}{
		{
			name:    "no products",
			setup:   func(e *testEnv) *pb.PostOrderRequest { return &pb.PostOrderRequest{AccountId: e.addAccount()} },
			want:    codes.InvalidArgument,
			noCalls: true,
		},
		{
			name: "zero quantity",
			setup: func(e *testEnv) *pb.PostOrderRequest {
				return &pb.PostOrderRequest{AccountId: e.addAccount(), Products: []*pb.PostOrderRequest_OrderProduct{item(e.addProduct("M", 1), 0)}}
			},
			want:    codes.InvalidArgument,
			noCalls: true,
		},
		{
			name: "missing account",
			setup: func(e *testEnv) *pb.PostOrderRequest {
				return &pb.PostOrderRequest{AccountId: uuid.NewString(), Products: []*pb.PostOrderRequest_OrderProduct{item(e.addProduct("M", 1), 1)}}
			},
			want: codes.NotFound,
		},
		{
			name: "account service failing is not reported as not found",
			setup: func(e *testEnv) *pb.PostOrderRequest {
				e.account.err = status.Error(codes.Internal, "boom")
				return &pb.PostOrderRequest{AccountId: uuid.NewString(), Products: []*pb.PostOrderRequest_OrderProduct{item(e.addProduct("M", 1), 1)}}
			},
			want: codes.Unavailable,
		},
		{
			name: "catalog service failing",
			setup: func(e *testEnv) *pb.PostOrderRequest {
				e.catalog.err = status.Error(codes.Internal, "boom")
				return &pb.PostOrderRequest{AccountId: e.addAccount(), Products: []*pb.PostOrderRequest_OrderProduct{item(uuid.NewString(), 1)}}
			},
			want: codes.Unavailable,
		},
		{
			name: "only unknown products",
			setup: func(e *testEnv) *pb.PostOrderRequest {
				return &pb.PostOrderRequest{AccountId: e.addAccount(), Products: []*pb.PostOrderRequest_OrderProduct{item(uuid.NewString(), 1)}}
			},
			want: codes.InvalidArgument,
		},
		{
			name: "total too large for the database",
			setup: func(e *testEnv) *pb.PostOrderRequest {
				return &pb.PostOrderRequest{AccountId: e.addAccount(), Products: []*pb.PostOrderRequest_OrderProduct{item(e.addProduct("Avión", 1e9), 100)}}
			},
			want: codes.InvalidArgument,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)
			req := tt.setup(env)

			_, err := env.client.PostOrder(context.Background(), req)

			if status.Code(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", status.Code(err), err, tt.want)
			}
			if tt.noCalls && (env.account.calls > 0 || len(env.catalog.requests) > 0) {
				t.Error("invalid request must be rejected before calling other services")
			}
			if len(env.repo.orders) != 0 {
				t.Error("failed order must not be stored")
			}
		})
	}
}

func TestPostOrderAccountServiceDown(t *testing.T) {
	// Nothing listens on this address once the listener is closed
	lis := listen(t)
	deadAddr := lis.Addr().String()
	lis.Close()

	catLis := listen(t)
	cat := &fakeCatalogServer{products: map[string]*catalogpb.Product{}}
	serve(t, catLis, func(s *grpc.Server) { catalogpb.RegisterCatalogServiceServer(s, cat) })
	client := startOrderServer(t, &fakeRepository{}, deadAddr, catLis.Addr().String())

	_, err := client.PostOrder(context.Background(), &pb.PostOrderRequest{
		AccountId: uuid.NewString(),
		Products:  []*pb.PostOrderRequest_OrderProduct{item("p", 1)},
	})

	if status.Code(err) != codes.Unavailable {
		t.Fatalf("code = %v (%v), want Unavailable", status.Code(err), err)
	}
}

func TestPostOrderDatabaseErrorIsHidden(t *testing.T) {
	env := newTestEnv(t)
	env.repo.putErr = errors.New(`pq: duplicate key value violates unique constraint "order_products_pkey"`)

	_, err := env.client.PostOrder(context.Background(), &pb.PostOrderRequest{
		AccountId: env.addAccount(),
		Products:  []*pb.PostOrderRequest_OrderProduct{item(env.addProduct("M", 1), 1)},
	})

	st := status.Convert(err)
	if st.Code() != codes.Internal || st.Message() != "internal error" {
		t.Fatalf("got %v %q, want Internal with a generic message", st.Code(), st.Message())
	}
}

func TestGetOrdersForAccount(t *testing.T) {
	ctx := context.Background()

	t.Run("account without orders does not call the catalog", func(t *testing.T) {
		env := newTestEnv(t)

		res, err := env.client.GetOrdersForAccount(ctx, &pb.GetOrdersForAccountRequest{AccountId: env.addAccount()})

		if err != nil || len(res.Orders) != 0 {
			t.Fatalf("got (%v, %v), want no orders", res, err)
		}
		// With no ids, catalog's GetProducts would return the whole catalog
		if len(env.catalog.requests) != 0 {
			t.Errorf("catalog called with %v", env.catalog.requests)
		}
	})

	t.Run("products are enriched with a single catalog call", func(t *testing.T) {
		env := newTestEnv(t)
		acc := env.addAccount()
		mouse := env.addProduct("Mouse", 20)
		keyboard := env.addProduct("Teclado", 50)
		for _, products := range [][]*pb.PostOrderRequest_OrderProduct{
			{item(mouse, 1), item(keyboard, 1)},
			{item(mouse, 2)},
		} {
			if _, err := env.client.PostOrder(ctx, &pb.PostOrderRequest{AccountId: acc, Products: products}); err != nil {
				t.Fatal(err)
			}
		}
		env.catalog.requests = nil

		res, err := env.client.GetOrdersForAccount(ctx, &pb.GetOrdersForAccountRequest{AccountId: acc})

		if err != nil || len(res.Orders) != 2 {
			t.Fatalf("got (%v, %v), want 2 orders", res, err)
		}
		if len(env.catalog.requests) != 1 || len(env.catalog.requests[0]) != 2 {
			t.Errorf("catalog requests = %v, want one call with 2 unique ids", env.catalog.requests)
		}
		for _, o := range res.Orders {
			for _, p := range o.Products {
				if p.Name == "" {
					t.Errorf("product %s not enriched", p.Id)
				}
			}
		}
	})

	t.Run("product deleted from the catalog keeps id and quantity", func(t *testing.T) {
		env := newTestEnv(t)
		acc := env.addAccount()
		mouse := env.addProduct("Mouse", 20)
		if _, err := env.client.PostOrder(ctx, &pb.PostOrderRequest{AccountId: acc, Products: []*pb.PostOrderRequest_OrderProduct{item(mouse, 4)}}); err != nil {
			t.Fatal(err)
		}
		delete(env.catalog.products, mouse)

		res, err := env.client.GetOrdersForAccount(ctx, &pb.GetOrdersForAccountRequest{AccountId: acc})

		if err != nil {
			t.Fatal(err)
		}
		p := res.Orders[0].Products[0]
		if p.Id != mouse || p.Quantity != 4 || p.Name != "" {
			t.Errorf("product = %+v, want id and quantity without catalog data", p)
		}
		// The stored total does not change when the catalog changes
		if res.Orders[0].TotalPrice != 80 {
			t.Errorf("total = %v, want 80", res.Orders[0].TotalPrice)
		}
	})

	t.Run("database error is hidden", func(t *testing.T) {
		env := newTestEnv(t)
		env.repo.getErr = errors.New("pq: connection refused")

		_, err := env.client.GetOrdersForAccount(ctx, &pb.GetOrdersForAccountRequest{AccountId: env.addAccount()})

		st := status.Convert(err)
		if st.Code() != codes.Internal || st.Message() != "internal error" {
			t.Fatalf("got %v %q, want Internal with a generic message", st.Code(), st.Message())
		}
	})

	t.Run("catalog failure", func(t *testing.T) {
		env := newTestEnv(t)
		acc := env.addAccount()
		if _, err := env.client.PostOrder(ctx, &pb.PostOrderRequest{AccountId: acc, Products: []*pb.PostOrderRequest_OrderProduct{item(env.addProduct("M", 1), 1)}}); err != nil {
			t.Fatal(err)
		}
		env.catalog.err = status.Error(codes.Internal, "boom")

		_, err := env.client.GetOrdersForAccount(ctx, &pb.GetOrdersForAccountRequest{AccountId: acc})
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("code = %v (%v), want Unavailable", status.Code(err), err)
		}
	})
}
