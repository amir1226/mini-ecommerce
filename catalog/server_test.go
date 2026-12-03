package catalog

import (
	"context"
	"errors"
	"math"
	"net"
	"testing"

	"github.com/amir1226/mini-ecommerce/catalog/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// startTestServer runs the real gRPC server with the given service on a random
// local port and returns a real Client connected to it.
func startTestServer(t *testing.T, s Service) *Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pb.RegisterCatalogServiceServer(server, &grpcServer{service: s})
	go server.Serve(lis)
	t.Cleanup(server.Stop)

	client, err := NewClient(lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestGRPCGetProductsRouting(t *testing.T) {
	repo := newFakeRepository()
	client := startTestServer(t, NewService(repo, newFakeStorage()))
	ctx := context.Background()
	p, err := client.PostProduct(ctx, "Mouse", "inalámbrico", 20)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		ids       []string
		query     string
		wantCall  string
		wantTotal int
	}{
		{name: "no filters lists the catalog", wantCall: "list", wantTotal: 1},
		{name: "ids only", ids: []string{p.ID}, wantCall: "ids", wantTotal: 1},
		{name: "unknown ids", ids: []string{"nope"}, wantCall: "ids", wantTotal: 0},
		{name: "query only", query: "mouse", wantCall: "search", wantTotal: 1},
		// When both are sent the search wins; ids are ignored
		{name: "query takes precedence over ids", ids: []string{"nope"}, query: "mouse", wantCall: "search", wantTotal: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			products, total, err := client.GetProducts(ctx, tt.ids, tt.query, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if repo.lastCall != tt.wantCall {
				t.Errorf("repository call = %q, want %q", repo.lastCall, tt.wantCall)
			}
			if total != tt.wantTotal || len(products) != tt.wantTotal {
				t.Errorf("got %d products and total %d, want %d", len(products), total, tt.wantTotal)
			}
		})
	}
}

func TestGRPCErrorCodes(t *testing.T) {
	client := startTestServer(t, NewService(newFakeRepository(), newFakeStorage()))
	ctx := context.Background()

	tests := []struct {
		name string
		call func() error
		want codes.Code
	}{
		{"missing product", func() error {
			_, err := client.GetProduct(ctx, "missing")
			return err
		}, codes.NotFound},
		{"empty name", func() error {
			_, err := client.PostProduct(ctx, "", "", 1)
			return err
		}, codes.InvalidArgument},
		{"NaN price", func() error {
			_, err := client.PostProduct(ctx, "X", "", math.NaN())
			return err
		}, codes.InvalidArgument},
		{"pagination beyond the result window", func() error {
			_, _, err := client.GetProducts(ctx, nil, "", 10000, 1)
			return err
		}, codes.InvalidArgument},
		{"search pagination beyond the result window", func() error {
			_, _, err := client.GetProducts(ctx, nil, "mouse", 10000, 1)
			return err
		}, codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); status.Code(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", status.Code(err), err, tt.want)
			}
		})
	}
}

func TestGRPCInternalErrorsAreHidden(t *testing.T) {
	repo := newFakeRepository()
	repo.err = errors.New("elasticsearch search error: [500] cluster_block_exception")
	client := startTestServer(t, NewService(repo, newFakeStorage()))

	_, _, err := client.GetProducts(context.Background(), nil, "", 0, 0)

	st := status.Convert(err)
	if st.Code() != codes.Internal || st.Message() != "internal error" {
		t.Fatalf("got %v %q, want Internal with a generic message", st.Code(), st.Message())
	}
}
