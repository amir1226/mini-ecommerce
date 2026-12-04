package account

import (
	"context"
	"net"
	"testing"
	"time"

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

func TestGRPCRegisterLoginAndGetAccount(t *testing.T) {
	s := testService(t, newFakeRepository(), "admin@example.com")
	client := startTestServer(t, s)
	ctx := context.Background()

	registered, err := client.Register(ctx, "  Ana  ", "Admin@Example.com", validPassword)
	if err != nil {
		t.Fatal(err)
	}
	want := Account{ID: registered.Account.ID, Name: "Ana", Email: "admin@example.com", Role: RoleAdmin}
	if registered.Account != want {
		t.Fatalf("registered = %+v, want %+v", registered.Account, want)
	}
	// The expiration travels as unix seconds and comes back in UTC
	if registered.ExpiresAt.Location() != time.UTC || time.Until(registered.ExpiresAt) < 59*time.Minute {
		t.Errorf("expiresAt = %v", registered.ExpiresAt)
	}

	loggedIn, err := client.Login(ctx, "admin@example.com", validPassword)
	if err != nil {
		t.Fatal(err)
	}
	if loggedIn.Account != want {
		t.Errorf("logged in = %+v, want %+v", loggedIn.Account, want)
	}
	claims, err := s.tokens.Verify(loggedIn.Token)
	if err != nil || claims.AccountID != want.ID || claims.Role != RoleAdmin {
		t.Errorf("claims = %+v (%v)", claims, err)
	}

	got, err := client.GetAccount(ctx, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestGRPCErrorCodes(t *testing.T) {
	client := startTestServer(t, testService(t, newFakeRepository()))
	ctx := context.Background()
	if _, err := client.Register(ctx, "Ana", "ana@example.com", validPassword); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		call    func() error
		want    codes.Code
		wantMsg string
	}{
		{"get missing account", func() error {
			_, err := client.GetAccount(ctx, "00000000-0000-0000-0000-000000000000")
			return err
		}, codes.NotFound, ErrNotFound.Error()},
		{"get with invalid id", func() error {
			_, err := client.GetAccount(ctx, "not-a-uuid")
			return err
		}, codes.NotFound, ErrNotFound.Error()},
		{"register with empty name", func() error {
			_, err := client.Register(ctx, "", "b@example.com", validPassword)
			return err
		}, codes.InvalidArgument, ErrInvalidName.Error()},
		{"register with invalid email", func() error {
			_, err := client.Register(ctx, "Bob", "bob", validPassword)
			return err
		}, codes.InvalidArgument, ErrInvalidEmail.Error()},
		{"register with short password", func() error {
			_, err := client.Register(ctx, "Bob", "b@example.com", "short")
			return err
		}, codes.InvalidArgument, ErrInvalidPassword.Error()},
		{"register a taken email", func() error {
			_, err := client.Register(ctx, "Ana 2", "ana@example.com", validPassword)
			return err
		}, codes.AlreadyExists, ErrEmailTaken.Error()},
		{"login with a wrong password", func() error {
			_, err := client.Login(ctx, "ana@example.com", "wrong password")
			return err
		}, codes.Unauthenticated, ErrInvalidCredentials.Error()},
		{"login with an unknown email", func() error {
			_, err := client.Login(ctx, "nobody@example.com", validPassword)
			return err
		}, codes.Unauthenticated, ErrInvalidCredentials.Error()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := status.Convert(tt.call())
			if st.Code() != tt.want || st.Message() != tt.wantMsg {
				t.Fatalf("got %v %q, want %v %q", st.Code(), st.Message(), tt.want, tt.wantMsg)
			}
		})
	}
}

func TestGRPCInternalErrorsAreHidden(t *testing.T) {
	repo := newFakeRepository()
	repo.putErr = errorString(`pq: password authentication failed for user "account"`)
	repo.getErr = repo.putErr
	client := startTestServer(t, testService(t, repo))
	ctx := context.Background()

	_, registerErr := client.Register(ctx, "Ana", "ana@example.com", validPassword)
	_, loginErr := client.Login(ctx, "ana@example.com", validPassword)
	for _, err := range []error{registerErr, loginErr} {
		st := status.Convert(err)
		if st.Code() != codes.Internal || st.Message() != "internal error" {
			t.Fatalf("got %v %q, want Internal without details", st.Code(), st.Message())
		}
	}
}

func TestGRPCGetAccountsReturnsRealTotal(t *testing.T) {
	repo := newFakeRepository()
	client := startTestServer(t, testService(t, repo))
	ctx := context.Background()
	for _, email := range []string{"ana@example.com", "carlos@example.com", "lucia@example.com"} {
		if _, err := client.Register(ctx, "X", email, validPassword); err != nil {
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
