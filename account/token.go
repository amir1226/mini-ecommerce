package account

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Roles of an account
const (
	RoleCustomer = "customer"
	RoleAdmin    = "admin"
)

const (
	// tokenIssuer is checked when a token is verified, so that tokens signed with
	// the same secret for another purpose are not accepted
	tokenIssuer = "mini-ecommerce/account"
	// MinSecretLength is the shortest accepted signing secret: HMAC-SHA256 needs a
	// key of at least 32 bytes to be as strong as the hash
	MinSecretLength = 32
)

var ErrInvalidToken = errors.New("invalid or expired token")

// Claims is what a token says about who sent a request
type Claims struct {
	AccountID string
	Role      string
	ExpiresAt time.Time
}

// Tokens issues and verifies the JSON Web Tokens that identify an account. They
// are signed with HMAC-SHA256 and a secret shared by the account service, which
// issues them, and the gateway, which verifies them.
type Tokens struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

type tokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// NewTokens returns tokens signed with secret and valid for ttl after they are
// issued. Verifying tokens does not use ttl.
func NewTokens(secret string, ttl time.Duration) (*Tokens, error) {
	if len(secret) < MinSecretLength {
		return nil, fmt.Errorf("the token secret must have at least %d bytes", MinSecretLength)
	}
	return &Tokens{secret: []byte(secret), ttl: ttl, now: time.Now}, nil
}

// Issue returns a signed token for the account and when it expires
func (t *Tokens) Issue(acc Account) (string, time.Time, error) {
	now := t.now()
	// JWT times have a resolution of seconds
	expires := now.Add(t.ttl).Truncate(time.Second)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{
		Role: acc.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   acc.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	})
	signed, err := token.SignedString(t.secret)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expires, nil
}

// Verify checks the signature, issuer and expiration of a token and returns its
// claims. Any problem gives ErrInvalidToken.
func (t *Tokens) Verify(token string) (*Claims, error) {
	var claims tokenClaims
	_, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return t.secret, nil },
		// Only HS256: never let the token choose the algorithm ("none", or RS256
		// with the secret taken as a public key)
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(t.now),
	)
	if err != nil || claims.Subject == "" {
		return nil, ErrInvalidToken
	}
	return &Claims{AccountID: claims.Subject, Role: claims.Role, ExpiresAt: claims.ExpiresAt.Time}, nil
}
