// Package identity proves who sent an internal request: auth signs a short token, every service verifies it.
package identity

import (
	"crypto/ed25519"
	"encoding/base64"
	"time"
	"uuid"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rotisserie/eris"

	"github.com/LiquidCats/hive/internal/kernel/ports"
	"github.com/LiquidCats/hive/internal/kernel/values"
)

const (
	issuer   = "hive-auth"
	audience = "hive"

	// TTL covers one request: the gateway asks for a new token every time.
	TTL = time.Minute
	// leeway tolerates clock differences between nodes.
	leeway = 30 * time.Second
)

// ErrInvalidToken is any token that does not prove an identity.
var ErrInvalidToken = eris.New("invalid identity token")

// Identity is the signed-in user behind a request.
type Identity struct {
	UserID values.UserID
	Role   values.Role
}

type claims struct {
	jwt.RegisteredClaims

	Role string `json:"role"`
}

// Signer issues tokens; only auth holds one.
type Signer struct {
	key   ed25519.PrivateKey
	clock ports.Clock
}

// NewSigner takes the base64 32-byte Ed25519 seed.
func NewSigner(seed string, clock ports.Clock) (*Signer, error) {
	raw, err := decodeKey(seed, ed25519.SeedSize)
	if err != nil {
		return nil, eris.Wrap(err, "identity private key")
	}

	return &Signer{key: ed25519.NewKeyFromSeed(raw), clock: clock}, nil
}

// Verifier returns the verifier for this signer's tokens.
func (s *Signer) Verifier() *Verifier {
	public, _ := s.key.Public().(ed25519.PublicKey)

	return &Verifier{key: public, clock: s.clock}
}

// Sign returns a token for the identity, valid for [TTL].
func (s *Signer) Sign(id Identity) (string, error) {
	now := s.clock.Now()

	//nolint:exhaustruct // no token ID and no "not before"
	token, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   id.UserID.String(),
			Audience:  jwt.ClaimStrings{audience},
			ExpiresAt: jwt.NewNumericDate(now.Add(TTL)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
		Role: id.Role.String(),
	}).SignedString(s.key)

	return token, eris.Wrap(err, "sign identity token")
}

// Verifier checks tokens with the public key.
type Verifier struct {
	key   ed25519.PublicKey
	clock ports.Clock
}

// NewVerifier takes the base64 32-byte Ed25519 public key.
func NewVerifier(publicKey string, clock ports.Clock) (*Verifier, error) {
	raw, err := decodeKey(publicKey, ed25519.PublicKeySize)
	if err != nil {
		return nil, eris.Wrap(err, "identity public key")
	}

	return &Verifier{key: raw, clock: clock}, nil
}

// Verify returns the identity in the token; [ErrInvalidToken] if anything about it is wrong.
func (v *Verifier) Verify(token string) (Identity, error) {
	var c claims

	_, err := jwt.ParseWithClaims(token, &c,
		func(*jwt.Token) (any, error) { return v.key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(audience),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(leeway),
		jwt.WithTimeFunc(v.clock.Now),
	)
	if err != nil {
		return Identity{}, eris.Wrap(ErrInvalidToken, err.Error())
	}

	id, err := uuid.Parse(c.Subject)
	if err != nil {
		return Identity{}, eris.Wrap(ErrInvalidToken, "subject")
	}

	var role values.Role
	if err = role.UnmarshalText([]byte(c.Role)); err != nil {
		return Identity{}, eris.Wrap(ErrInvalidToken, "role")
	}

	return Identity{UserID: id, Role: role}, nil
}

func decodeKey(encoded string, size int) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, eris.Wrap(err, "decode base64")
	}

	if len(raw) != size {
		return nil, eris.Errorf("must be %d bytes, got %d", size, len(raw))
	}

	return raw, nil
}
