package account

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestNewTokensSecretLength(t *testing.T) {
	if _, err := NewTokens(strings.Repeat("a", MinSecretLength-1), time.Hour); err == nil {
		t.Error("a short secret was accepted")
	}
	if _, err := NewTokens(strings.Repeat("a", MinSecretLength), time.Hour); err != nil {
		t.Errorf("a secret of %d bytes was rejected: %v", MinSecretLength, err)
	}
}

func TestTokenRoundTrip(t *testing.T) {
	tokens := testTokens(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 500, time.UTC)
	tokens.now = func() time.Time { return now }

	token, expires, err := tokens.Issue(Account{ID: "acc-1", Role: RoleAdmin, Email: "a@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Add(time.Hour).Truncate(time.Second); !expires.Equal(want) {
		t.Errorf("expires = %v, want %v", expires, want)
	}
	claims, err := tokens.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.AccountID != "acc-1" || claims.Role != RoleAdmin || !claims.ExpiresAt.Equal(expires) {
		t.Errorf("claims = %+v", claims)
	}
	// The token is only signed, not encrypted: it must not carry personal data
	if payload, _ := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1]); strings.Contains(string(payload), "a@example.com") {
		t.Errorf("the token contains the email: %s", payload)
	}
}

func TestTokenExpiration(t *testing.T) {
	tokens := testTokens(t)
	now := time.Now()
	tokens.now = func() time.Time { return now }
	token, expires, err := tokens.Issue(Account{ID: "acc-1", Role: RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}

	tokens.now = func() time.Time { return expires.Add(-time.Second) }
	if _, err := tokens.Verify(token); err != nil {
		t.Errorf("token rejected a second before it expires: %v", err)
	}
	tokens.now = func() time.Time { return expires.Add(time.Second) }
	if _, err := tokens.Verify(token); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("expired token: error = %v, want %v", err, ErrInvalidToken)
	}
}

func TestVerifyRejectsForgedTokens(t *testing.T) {
	tokens := testTokens(t)
	valid, _, err := tokens.Issue(Account{ID: "acc-1", Role: RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}
	future := jwt.NewNumericDate(time.Now().Add(time.Hour))
	sign := func(method jwt.SigningMethod, key any, claims jwt.Claims) string {
		s, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	claims := func(issuer, subject string, exp *jwt.NumericDate) tokenClaims {
		return tokenClaims{Role: RoleAdmin, RegisteredClaims: jwt.RegisteredClaims{Issuer: issuer, Subject: subject, ExpiresAt: exp}}
	}
	parts := strings.Split(valid, ".")
	// The payload of the valid token with the role changed to admin, keeping its signature
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"role":"admin","iss":"mini-ecommerce/account","sub":"acc-1","exp":9999999999}`)) + "." + parts[2]

	tests := []struct {
		name, token string
	}{
		{"empty", ""},
		{"garbage", "not.a.token"},
		{"payload changed after signing", tampered},
		{"signed with another secret", sign(jwt.SigningMethodHS256, []byte("another-secret-that-is-long-enough-too"), claims(tokenIssuer, "acc-1", future))},
		{"alg none", sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, claims(tokenIssuer, "acc-1", future))},
		{"HS512 with the right secret", sign(jwt.SigningMethodHS512, []byte(testSecret), claims(tokenIssuer, "acc-1", future))},
		{"another issuer", sign(jwt.SigningMethodHS256, []byte(testSecret), claims("someone-else", "acc-1", future))},
		{"without expiration", sign(jwt.SigningMethodHS256, []byte(testSecret), claims(tokenIssuer, "acc-1", nil))},
		{"without subject", sign(jwt.SigningMethodHS256, []byte(testSecret), claims(tokenIssuer, "", future))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := tokens.Verify(tt.token)
			if !errors.Is(err, ErrInvalidToken) || claims != nil {
				t.Fatalf("got (%+v, %v), want %v", claims, err, ErrInvalidToken)
			}
		})
	}
}
