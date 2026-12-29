package identity

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/values"
)

// Metadata keys the gateway sets. It never copies them from a browser request.
const (
	TokenKey   = "x-hive-identity"
	SessionKey = "x-hive-session"
)

// SessionCookie holds the session value in the browser: auth sets it, the gateway reads it.
const SessionCookie = "session"

// Access says who may call a method.
type Access struct {
	public bool
	role   values.Role
}

// Public methods need no token.
func Public() Access { return Access{public: true, role: values.RoleUser} }

// AtLeast methods need a token with the role or a higher one.
func AtLeast(role values.Role) Access { return Access{public: false, role: role} }

// Rules maps full gRPC method names to who may call them.
type Rules map[string]Access

type contextKey struct{}

// FromContext returns who called; ok is false in public methods.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(contextKey{}).(Identity)

	return id, ok
}

// Interceptor verifies the token and the role before a method runs. Methods missing from rules are refused,
// so a new method is closed until someone decides who may call it.
func Interceptor(verifier *Verifier, rules Rules) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		access, listed := rules[info.FullMethod]
		if !listed {
			return nil, forbidden()
		}

		if access.public {
			return next(ctx, req)
		}

		// More than one token means someone added theirs to the gateway's.
		tokens := metadata.ValueFromIncomingContext(ctx, TokenKey)
		if len(tokens) != 1 {
			return nil, unauthenticated()
		}

		id, err := verifier.Verify(tokens[0])
		if err != nil {
			return nil, unauthenticated()
		}

		if id.Role < access.role {
			return nil, forbidden()
		}

		return next(context.WithValue(ctx, contextKey{}, id), req)
	}
}

func unauthenticated() error {
	return rpcerr.New(codes.Unauthenticated, "unauthenticated", "Sign in required")
}

func forbidden() error {
	return rpcerr.New(codes.PermissionDenied, "forbidden", "You do not have permission to do that")
}
