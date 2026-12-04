package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/amir1226/mini-ecommerce/account"
	"github.com/amir1226/mini-ecommerce/catalog"
	"github.com/amir1226/mini-ecommerce/order"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// requestTimeout bounds every call from the gateway to a microservice
const requestTimeout = 5 * time.Second

func withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, requestTimeout)
}

// grpcError turns a gRPC error into a client-friendly error.
// Errors caused by the request (validation, not found, wrong credentials...)
// are passed through; anything else is logged and hidden behind a generic message.
func grpcError(op string, err error) error {
	st := status.Convert(err)
	switch st.Code() {
	case codes.InvalidArgument, codes.NotFound, codes.FailedPrecondition, codes.AlreadyExists, codes.Unauthenticated:
		return errors.New(st.Message())
	default:
		log.Printf("%s: %v", op, err)
		return errors.New("internal error")
	}
}

// Page size limits; they match the ones enforced by the account and catalog services
const (
	defaultPageSize = 100
	maxPageSize     = 100
)

// paginationValues returns the effective skip and take: negative values become 0,
// and a missing or out-of-range take becomes the default page size.
func paginationValues(p *PaginationInput) (uint64, uint64) {
	var skip, take uint64
	if p != nil && p.Skip != nil && *p.Skip > 0 {
		skip = uint64(*p.Skip)
	}
	if p != nil && p.Take != nil && *p.Take > 0 {
		take = uint64(*p.Take)
	}
	if take == 0 || take > maxPageSize {
		take = defaultPageSize
	}
	return skip, take
}

// hasMore reports whether there are results after the current page
func hasMore(skip uint64, pageLen int, total int) bool {
	return int(skip)+pageLen < total
}

func toGraphQLOrder(o order.Order) *Order {
	products := make([]*OrderedProduct, 0, len(o.Products))
	for _, p := range o.Products {
		products = append(products, &OrderedProduct{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Price:       p.Price,
			Quantity:    int(p.Quantity),
		})
	}
	return &Order{
		ID:         o.ID,
		CreatedAt:  o.CreatedAt,
		TotalPrice: o.TotalPrice,
		Products:   products,
	}
}

func toGraphQLProduct(p catalog.Product) *Product {
	images := make([]*ProductImage, 0, len(p.Images))
	for _, img := range p.Images {
		images = append(images, &ProductImage{Key: img.Key, URL: img.URL})
	}
	return &Product{
		ID:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		Price:       p.Price,
		Images:      images,
	}
}

func toGraphQLAccount(a account.Account) *Account {
	return &Account{ID: a.ID, Name: a.Name, Email: a.Email, Role: a.Role}
}

func toAuthPayload(s *account.Session) *AuthPayload {
	return &AuthPayload{Token: s.Token, ExpiresAt: s.ExpiresAt, Account: toGraphQLAccount(s.Account)}
}
