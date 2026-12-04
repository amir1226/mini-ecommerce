package main

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/amir1226/mini-ecommerce/account"
)

var (
	errUnauthenticated = errors.New("authentication required")
	errForbidden       = errors.New("admin role required")
)

type authKey struct{}

// authState is what the Authorization header of a request said
type authState struct {
	claims *account.Claims
	// err is set when a header was sent but its token is not valid
	err error
}

// authMiddleware verifies the token of the Authorization header ("Bearer
// <token>") and leaves the result in the request context. Requests without a
// valid token still go through: public queries do not need one, and the
// resolvers that do return an error (see currentUser and requireAdmin).
func authMiddleware(tokens *account.Tokens, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if header == "" {
			next.ServeHTTP(w, r)
			return
		}
		var state authState
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			state.err = account.ErrInvalidToken
		} else {
			state.claims, state.err = tokens.Verify(strings.TrimSpace(token))
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authKey{}, state)))
	})
}

// currentUser returns who sent the request, or an error if no valid token was sent
func currentUser(ctx context.Context) (*account.Claims, error) {
	state, _ := ctx.Value(authKey{}).(authState)
	if state.err != nil {
		return nil, state.err
	}
	if state.claims == nil {
		return nil, errUnauthenticated
	}
	return state.claims, nil
}

// requireAdmin returns an error unless the request was sent by an admin. The
// role is the one in the token, so a change of role applies from the next login.
func requireAdmin(ctx context.Context) error {
	user, err := currentUser(ctx)
	if err != nil {
		return err
	}
	if user.Role != account.RoleAdmin {
		return errForbidden
	}
	return nil
}
