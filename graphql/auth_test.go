package main

import (
	"strings"
	"testing"
	"time"

	"github.com/99designs/gqlgen/client"
	"github.com/amir1226/mini-ecommerce/account"
	accountpb "github.com/amir1226/mini-ecommerce/account/pb"
)

func TestRegisterAndLogin(t *testing.T) {
	env := newGatewayEnv(t)
	env.accounts.accounts = []*accountpb.Account{{Id: "a1", Name: "Ana", Email: "ana@example.com", Role: "customer"}}

	type payload struct {
		Token     string
		ExpiresAt string
		Account   struct{ ID, Name, Email, Role string }
	}

	t.Run("register", func(t *testing.T) {
		var r struct{ Register payload }
		env.gql.MustPost(`mutation { register(input: {name: "Bob", email: "bob@example.com", password: "a password"}) {
			token expiresAt account { id name email role } } }`, &r)

		got := r.Register
		if got.Token != "token-new" || got.ExpiresAt != "2026-11-23T02:13:20Z" || got.Account.Email != "bob@example.com" || got.Account.Role != "customer" {
			t.Errorf("got %+v", got)
		}
		req := env.accounts.registerReqs[len(env.accounts.registerReqs)-1]
		if req.Name != "Bob" || req.Email != "bob@example.com" || req.Password != "a password" {
			t.Errorf("account service got %+v", req)
		}
	})
	t.Run("login", func(t *testing.T) {
		var r struct{ Login payload }
		env.gql.MustPost(`mutation { login(input: {email: "ana@example.com", password: "right password"}) { token account { id name } } }`, &r)
		if r.Login.Token != "token-a1" || r.Login.Account.Name != "Ana" {
			t.Errorf("got %+v", r.Login)
		}
	})

	errorTests := []struct {
		name, mutation, wantMsg string
	}{
		{"wrong password", `mutation { login(input: {email: "ana@example.com", password: "wrong"}) { token } }`, "invalid email or password"},
		{"validation error", `mutation { register(input: {name: "", email: "x@example.com", password: "a password"}) { token } }`, "between 1 and 24"},
		{"taken email", `mutation { register(input: {name: "X", email: "taken@example.com", password: "a password"}) { token } }`, "email already registered"},
	}
	for _, tt := range errorTests {
		t.Run(tt.name+" is shown", func(t *testing.T) {
			var r map[string]any
			if err := env.gql.Post(tt.mutation, &r); err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("error = %v, want %q", err, tt.wantMsg)
			}
		})
	}
}

func TestMe(t *testing.T) {
	env := newGatewayEnv(t)
	env.accounts.accounts = []*accountpb.Account{{Id: "a1", Name: "Ana", Email: "ana@example.com", Role: "customer"}}

	var r struct {
		Me struct{ ID, Name, Email, Role string }
	}
	env.customer.MustPost(`{ me { id name email role } }`, &r)
	if r.Me.ID != "a1" || r.Me.Email != "ana@example.com" || r.Me.Role != "customer" {
		t.Errorf("me = %+v", r.Me)
	}

	t.Run("account deleted after logging in", func(t *testing.T) {
		err := env.client(t, "gone", account.RoleCustomer).Post(`{ me { id } }`, &r)
		if err == nil || !strings.Contains(err.Error(), "account not found") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestAuthorizationHeader(t *testing.T) {
	env := newGatewayEnv(t)
	env.accounts.accounts = []*accountpb.Account{{Id: "a1", Name: "Ana"}}

	expired, err := account.NewTokens(testSecret, -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	expiredToken, _, err := expired.Issue(account.Account{ID: "a1", Role: account.RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}
	otherSecret, err := account.NewTokens("another-secret-that-is-long-enough-too", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	forgedToken, _, err := otherSecret.Issue(account.Account{ID: "a1", Role: account.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	validToken, _, err := env.tokens.Issue(account.Account{ID: "a1", Role: account.RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, header, wantErr string
	}{
		{"no header", "", "authentication required"},
		{"valid token", "Bearer " + validToken, ""},
		{"scheme in lower case", "bearer " + validToken, ""},
		{"token without scheme", validToken, "invalid or expired token"},
		{"another scheme", "Basic " + validToken, "invalid or expired token"},
		{"empty token", "Bearer ", "invalid or expired token"},
		{"garbage", "Bearer abc.def.ghi", "invalid or expired token"},
		{"expired token", "Bearer " + expiredToken, "invalid or expired token"},
		{"signed with another secret", "Bearer " + forgedToken, "invalid or expired token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []client.Option
			if tt.header != "" {
				opts = append(opts, client.AddHeader("Authorization", tt.header))
			}
			var r map[string]any
			err := env.gql.Post(`{ me { id } }`, &r, opts...)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}

	t.Run("an invalid token does not block public queries", func(t *testing.T) {
		var r map[string]any
		if err := env.gql.Post(`{ products { total } }`, &r, client.AddHeader("Authorization", "Bearer "+forgedToken)); err != nil {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestPermissions(t *testing.T) {
	env := newGatewayEnv(t)
	env.accounts.accounts = []*accountpb.Account{{Id: "a1", Name: "Ana"}, {Id: "admin-1", Name: "Admin"}}
	env.addProducts("mouse")

	const (
		anyone   = iota
		loggedIn // customer or admin
		admin
	)
	operations := []struct {
		name  string
		query string
		who   int
	}{
		{"products", `{ products { total } }`, anyone},
		{"me", `{ me { id } }`, loggedIn},
		{"createOrder", `mutation { createOrder(input: {products: [{id: "id-mouse", quantity: 1}]}) { id } }`, loggedIn},
		{"accounts", `{ accounts { total } }`, admin},
		{"account by id", `{ accounts(id: "a1") { total } }`, admin},
		{"createProduct", `mutation { createProduct(input: {name: "X", description: "Y", price: 1}) { id } }`, admin},
		{"requestProductImageUpload", `mutation { requestProductImageUpload(input: {productId: "id-mouse", contentType: "image/png"}) { key } }`, admin},
		{"confirmProductImageUpload", `mutation { confirmProductImageUpload(input: {productId: "id-mouse", key: "k"}) { id } }`, admin},
		{"removeProductImage", `mutation { removeProductImage(input: {productId: "id-mouse", key: "k"}) { id } }`, admin},
	}
	callers := []struct {
		name   string
		client *client.Client
		level  int
	}{
		{"anonymous", env.gql, anyone},
		{"customer", env.customer, loggedIn},
		{"admin", env.admin, admin},
	}
	for _, op := range operations {
		for _, c := range callers {
			t.Run(op.name+"/"+c.name, func(t *testing.T) {
				env.catalog.imageCalls = nil
				var r map[string]any
				err := c.client.Post(op.query, &r)

				allowed := c.level >= op.who
				denied := err != nil && (strings.Contains(err.Error(), "authentication required") || strings.Contains(err.Error(), "admin role required"))
				if allowed == denied {
					t.Fatalf("allowed = %v, error = %v", allowed, err)
				}
				// A denied request must not reach the services
				if !allowed && len(env.catalog.imageCalls) > 0 {
					t.Errorf("catalog was called: %v", env.catalog.imageCalls)
				}
			})
		}
	}
}

func TestCreateOrderTakesTheAccountFromTheToken(t *testing.T) {
	env := newGatewayEnv(t)

	// The input no longer has an accountId: an order cannot be made for someone else
	var r map[string]any
	err := env.customer.Post(`mutation { createOrder(input: {accountId: "someone-else", products: [{id: "p", quantity: 1}]}) { id } }`, &r)
	if err == nil || !strings.Contains(err.Error(), "accountId") {
		t.Fatalf("error = %v, want unknown field accountId", err)
	}

	env.client(t, "b2", account.RoleCustomer).MustPost(`mutation { createOrder(input: {products: [{id: "p", quantity: 1}]}) { id } }`, &r)
	if got := env.orders.postReqs[len(env.orders.postReqs)-1].AccountId; got != "b2" {
		t.Errorf("order created for %q, want b2", got)
	}
}
