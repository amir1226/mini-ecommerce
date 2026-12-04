package main

import (
	"errors"
	"testing"
	"time"

	"github.com/amir1226/mini-ecommerce/order"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func intPtr(v int) *int { return &v }

func TestPaginationValues(t *testing.T) {
	tests := []struct {
		name     string
		input    *PaginationInput
		wantSkip uint64
		wantTake uint64
	}{
		{"nil pagination", nil, 0, 100},
		{"empty pagination", &PaginationInput{}, 0, 100},
		{"only skip", &PaginationInput{Skip: intPtr(20)}, 20, 100},
		{"only take", &PaginationInput{Take: intPtr(5)}, 0, 5},
		{"negative skip becomes 0", &PaginationInput{Skip: intPtr(-1), Take: intPtr(5)}, 0, 5},
		{"negative take uses the default", &PaginationInput{Take: intPtr(-5)}, 0, 100},
		{"zero take uses the default", &PaginationInput{Take: intPtr(0)}, 0, 100},
		{"take at the maximum", &PaginationInput{Take: intPtr(100)}, 0, 100},
		{"take above the maximum is capped", &PaginationInput{Take: intPtr(101)}, 0, 100},
		{"largest GraphQL Int", &PaginationInput{Skip: intPtr(2147483647), Take: intPtr(2147483647)}, 2147483647, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skip, take := paginationValues(tt.input)
			if skip != tt.wantSkip || take != tt.wantTake {
				t.Errorf("got skip=%d take=%d, want skip=%d take=%d", skip, take, tt.wantSkip, tt.wantTake)
			}
		})
	}
}

func TestHasMore(t *testing.T) {
	tests := []struct {
		name    string
		skip    uint64
		pageLen int
		total   int
		want    bool
	}{
		{"empty result", 0, 0, 0, false},
		{"single full page", 0, 5, 5, false},
		{"first of two pages", 0, 5, 6, true},
		{"page ends exactly at the total", 5, 5, 10, false},
		{"skip beyond the total", 50, 0, 10, false},
		{"skip inside the total but empty page", 5, 0, 10, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasMore(tt.skip, tt.pageLen, tt.total); got != tt.want {
				t.Errorf("hasMore(%d, %d, %d) = %v, want %v", tt.skip, tt.pageLen, tt.total, got, tt.want)
			}
		})
	}
}

func TestGRPCError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"invalid argument passes the message", status.Error(codes.InvalidArgument, "price must be positive"), "price must be positive"},
		{"not found passes the message", status.Error(codes.NotFound, "account not found"), "account not found"},
		{"already exists passes the message", status.Error(codes.AlreadyExists, "email already registered"), "email already registered"},
		{"unauthenticated passes the message", status.Error(codes.Unauthenticated, "invalid email or password"), "invalid email or password"},
		{"internal is hidden", status.Error(codes.Internal, "pq: password authentication failed"), "internal error"},
		{"unavailable is hidden", status.Error(codes.Unavailable, "connection refused 10.0.0.3:50051"), "internal error"},
		{"deadline is hidden", status.Error(codes.DeadlineExceeded, "context deadline exceeded"), "internal error"},
		{"non gRPC error is hidden", errors.New("dial tcp: lookup catalog: no such host"), "internal error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := grpcError("op", tt.err).Error(); got != tt.want {
				t.Errorf("message = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestToGraphQLOrder(t *testing.T) {
	created := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	got := toGraphQLOrder(order.Order{
		ID:         "o1",
		CreatedAt:  created,
		TotalPrice: 0.3,
		Products:   []order.OrderedProduct{{ID: "p", Name: "Clip", Price: 0.1, Quantity: 3}},
	})

	if got.ID != "o1" || !got.CreatedAt.Equal(created) || got.TotalPrice != 0.3 {
		t.Errorf("order = %+v", got)
	}
	if len(got.Products) != 1 || got.Products[0].Quantity != 3 || got.Products[0].Name != "Clip" {
		t.Errorf("products = %+v", got.Products)
	}

	t.Run("order without products has an empty list, not null", func(t *testing.T) {
		if got := toGraphQLOrder(order.Order{ID: "o2"}); got.Products == nil {
			t.Error("products is nil; [OrderedProduct!]! must not be null")
		}
	})
}
