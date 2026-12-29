package identity_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"testing"
	"time"
	"uuid"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/tests/mocks/kernelmocks"
)

var (
	now  = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	key  = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize))
	user = uuid.MustParse("01890a5d-ac96-774b-bcce-b302099a8057")
)

func at(t *testing.T, when time.Time) *kernelmocks.MockClock {
	t.Helper()

	clock := kernelmocks.NewMockClock(t)
	clock.EXPECT().Now().Return(when).Maybe()

	return clock
}

func newSigner(t *testing.T) *identity.Signer {
	t.Helper()

	signer, err := identity.NewSigner(base64.StdEncoding.EncodeToString(key.Seed()), at(t, now))
	require.NoError(t, err)

	return signer
}

func newVerifier(t *testing.T, when time.Time) *identity.Verifier {
	t.Helper()

	public, _ := key.Public().(ed25519.PublicKey)
	verifier, err := identity.NewVerifier(base64.StdEncoding.EncodeToString(public), at(t, when))
	require.NoError(t, err)

	return verifier
}

func TestToken_RoundTrip(t *testing.T) {
	t.Parallel()

	for _, role := range []values.Role{values.RoleUser, values.RoleAdmin, values.RoleOwner} {
		want := identity.Identity{UserID: user, Role: role}

		token, err := newSigner(t).Sign(want)
		require.NoError(t, err)

		got, err := newVerifier(t, now).Verify(token)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestVerify_Refuses(t *testing.T) {
	t.Parallel()

	claims := func(change func(jwt.MapClaims)) jwt.MapClaims {
		c := jwt.MapClaims{
			"iss": "hive-auth", "aud": "hive", "sub": user.String(), "role": "owner", "exp": now.Add(time.Minute).Unix(),
		}
		if change != nil {
			change(c)
		}

		return c
	}
	sign := func(method jwt.SigningMethod, key any, c jwt.MapClaims) string {
		token, err := jwt.NewWithClaims(method, c).SignedString(key)
		require.NoError(t, err)

		return token
	}
	public, _ := key.Public().(ed25519.PublicKey)
	otherKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, ed25519.SeedSize))

	// The helper itself makes a token that passes, so each refusal below has the reason in its name.
	_, validErr := newVerifier(t, now).Verify(sign(jwt.SigningMethodEdDSA, key, claims(nil)))
	require.NoError(t, validErr)

	tests := map[string]string{
		"empty":     "",
		"not a jwt": "token",
		"wrong key": sign(jwt.SigningMethodEdDSA, otherKey, claims(nil)),
		"no algorithm": sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType,
			claims(nil)),
		// The classic confusion attack: the public key used as an HMAC secret.
		"hmac with the public key": sign(jwt.SigningMethodHS256, []byte(public), claims(nil)),
		"wrong audience": sign(jwt.SigningMethodEdDSA, key,
			claims(func(c jwt.MapClaims) { c["aud"] = "other" })),
		"wrong issuer": sign(jwt.SigningMethodEdDSA, key,
			claims(func(c jwt.MapClaims) { c["iss"] = "other" })),
		"no expiry": sign(jwt.SigningMethodEdDSA, key,
			claims(func(c jwt.MapClaims) { delete(c, "exp") })),
		"expired": sign(jwt.SigningMethodEdDSA, key,
			claims(func(c jwt.MapClaims) { c["exp"] = now.Add(-time.Minute).Unix() })),
		"unknown role": sign(jwt.SigningMethodEdDSA, key,
			claims(func(c jwt.MapClaims) { c["role"] = "root" })),
		"subject is not an id": sign(jwt.SigningMethodEdDSA, key,
			claims(func(c jwt.MapClaims) { c["sub"] = "alice" })),
	}

	for name, token := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := newVerifier(t, now).Verify(token)

			assert.ErrorIs(t, err, identity.ErrInvalidToken)
		})
	}
}

func TestVerify_Lifetime(t *testing.T) {
	t.Parallel()

	token, err := newSigner(t).Sign(identity.Identity{UserID: user, Role: values.RoleUser})
	require.NoError(t, err)

	// 60 s of life and 30 s for clocks that disagree.
	_, err = newVerifier(t, now.Add(89*time.Second)).Verify(token)
	require.NoError(t, err)

	_, err = newVerifier(t, now.Add(91*time.Second)).Verify(token)
	require.ErrorIs(t, err, identity.ErrInvalidToken)
}

func TestNewKeys_Invalid(t *testing.T) {
	t.Parallel()

	for _, encoded := range []string{"", "not base64!", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		_, err := identity.NewSigner(encoded, at(t, now))
		require.Error(t, err, encoded)

		_, err = identity.NewVerifier(encoded, at(t, now))
		require.Error(t, err, encoded)
	}
}

func TestInterceptor(t *testing.T) {
	t.Parallel()

	token := func(role values.Role) string {
		signed, err := newSigner(t).Sign(identity.Identity{UserID: user, Role: role})
		require.NoError(t, err)

		return signed
	}
	rules := identity.Rules{
		"/public": identity.Public(),
		"/user":   identity.AtLeast(values.RoleUser),
		"/admin":  identity.AtLeast(values.RoleAdmin),
	}

	tests := []struct {
		name   string
		method string
		tokens []string
		want   string // reason; "" passes
	}{
		{name: "public without a token", method: "/public"},
		{name: "public ignores a bad token", method: "/public", tokens: []string{"bad"}},
		{name: "user", method: "/user", tokens: []string{token(values.RoleUser)}},
		{name: "owner may do what a user may", method: "/user", tokens: []string{token(values.RoleOwner)}},
		{name: "admin", method: "/admin", tokens: []string{token(values.RoleAdmin)}},
		{name: "no token", method: "/user", want: "unauthenticated"},
		{name: "bad token", method: "/user", tokens: []string{"bad"}, want: "unauthenticated"},
		{name: "two tokens", method: "/user", tokens: []string{token(values.RoleUser), token(values.RoleOwner)},
			want: "unauthenticated"},
		{name: "role too low", method: "/admin", tokens: []string{token(values.RoleUser)}, want: "forbidden"},
		{name: "unlisted method", method: "/new", tokens: []string{token(values.RoleOwner)}, want: "forbidden"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := metadata.NewIncomingContext(t.Context(), metadata.MD{identity.TokenKey: tt.tokens})
			called := false

			_, err := identity.Interceptor(newVerifier(t, now), rules)(ctx, nil,
				&grpc.UnaryServerInfo{FullMethod: tt.method},
				func(ctx context.Context, _ any) (any, error) {
					called = true

					caller, ok := identity.FromContext(ctx)
					assert.Equal(t, tt.method != "/public", ok)

					if ok {
						assert.Equal(t, user, caller.UserID)
					}

					return struct{}{}, nil
				})

			assert.Equal(t, tt.want, rpcerr.Reason(err))
			assert.Equal(t, tt.want == "", called)
		})
	}
}
