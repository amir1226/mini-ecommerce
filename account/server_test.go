package account

import (
	"context"
	"net"
	"testing"

	"github.com/amir1226/mini-ecommerce/account/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// startTestServer runs the real gRPC server on a random local port and returns
// a real Client connected to it, so tests cover server, client and error mapping.
func startTestServer(t *testing.T, s Service) *Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pb.RegisterAccountServiceServer(server, &grpcServer{service: s})
	go server.Serve(lis)
	t.Cleanup(server.Stop)

	client, err := NewClient(lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestGRPCPostAndGetAccount(t *testing.T) {
	client := startTestServer(t, NewService(newFakeRepository()))
	ctx := context.Background()

	created, err := client.PostAccount(ctx, "  Ana  ")
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "Ana" || created.ID == "" {
		t.Fatalf("created = %+v", created)
	}

	got, err := client.GetAccount(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if *got != *created {
		t.Fatalf("got %+v, want %+v", got, created)
	}
}

func TestGRPCErrorCodes(t *testing.T) {
	repo := newFakeRepository()
	client := startTestServer(t, NewService(repo))
	ctx := context.Background()

	tests := []struct {
		name string
		call func() error
		want codes.Code
	}{
		{"get missing account", func() error {
			_, err := client.GetAccount(ctx, "00000000-0000-0000-0000-000000000000")
			return err
		}, codes.NotFound},
		{"get with invalid id", func() error {
			_, err := client.GetAccount(ctx, "not-a-uuid")
			return err
		}, codes.NotFound},
		{"create with empty name", func() error {
			_, err := client.PostAccount(ctx, "")
			return err
		}, codes.InvalidArgument},
		{"create with name too long", func() error {
			_, err := client.PostAccount(ctx, "abcdefghijklmnopqrstuvwxyz")
			return err
		}, codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if status.Code(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", status.Code(err), err, tt.want)
			}
		})
	}
}

func TestGRPCInternalErrorsAreHidden(t *testing.T) {
	repo := newFakeRepository()
	repo.putErr = errorString(`pq: password authentication failed for user "account"`)
	client := startTestServer(t, NewService(repo))

	_, err := client.PostAccount(context.Background(), "Ana")

	st := status.Convert(err)
	if st.Code() != codes.Internal {
		t.Fatalf("code = %v, want Internal", st.Code())
	}
	if st.Message() != "internal error" {
		t.Fatalf("internal details leaked to the client: %q", st.Message())
	}
}

func TestGRPCGetAccountsReturnsRealTotal(t *testing.T) {
	repo := newFakeRepository()
	client := startTestServer(t, NewService(repo))
	ctx := context.Background()
	for _, name := range []string{"Ana", "Carlos", "Lucía"} {
		if _, err := client.PostAccount(ctx, name); err != nil {
			t.Fatal(err)
		}
	}

	// The fake repository returns an empty page; the total must still be the count
	accounts, total, err := client.GetAccounts(ctx, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(accounts) != 0 {
		t.Errorf("accounts = %v, want the page returned by the repository", accounts)
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }
