// Package server is the HTTP side of the gateway: it routes /api to the gRPC services.
// It holds no role rules: the services check the identity token themselves.
package server

import (
	"context"
	"net/http"
	"net/textproto"
	"time"

	"github.com/LiquidCats/libraries/logger"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"github.com/rotisserie/eris"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

const (
	maxBodyBytes = 64 << 10 // WebAuthn payloads are a few KB
	ratePerIP    = 10       // requests per second

	// requestTimeout stays below the HTTP write timeout, so that a slow service still gets a proper error reply.
	requestTimeout = 8 * time.Second
)

// New returns the handler for the API. The connections must use [ForwardSession] (auth) and [ForwardIdentity] (all).
func New(
	ctx context.Context,
	l logger.Logger,
	authConn, reconcilerConn *grpc.ClientConn,
	trustedOrigins []string,
) (http.Handler, error) {
	errs := errorWriter{log: l}
	mux := runtime.NewServeMux(
		// Browser headers never become metadata, so nobody can send an identity token of their own.
		runtime.WithIncomingHeaderMatcher(func(string) (string, bool) { return "", false }),
		runtime.WithOutgoingHeaderMatcher(func(key string) (string, bool) {
			return "Set-Cookie", textproto.CanonicalMIMEHeaderKey(key) == "Set-Cookie"
		}),
		runtime.WithErrorHandler(errs.handleError),
		runtime.WithRoutingErrorHandler(errs.handleRoutingError),
	)

	for _, register := range []func(context.Context, *runtime.ServeMux, *grpc.ClientConn) error{
		hivev1.RegisterAuthServiceHandler,
		hivev1.RegisterUserServiceHandler,
	} {
		if err := register(ctx, mux, authConn); err != nil {
			return nil, eris.Wrap(err, "register auth routes")
		}
	}

	for _, register := range []func(context.Context, *runtime.ServeMux, *grpc.ClientConn) error{
		hivev1.RegisterNodeServiceHandler,
		hivev1.RegisterRepositoryServiceHandler,
	} {
		if err := register(ctx, mux, reconcilerConn); err != nil {
			return nil, eris.Wrap(err, "register reconciler routes")
		}
	}

	// Rejects cross-origin non-GET browser requests (Sec-Fetch-Site / Origin); SameSite alone lets same-site
	// origins such as sibling subdomains through. The web app origins are trusted for a cross-origin API URL.
	csrf := http.NewCrossOriginProtection()
	for _, origin := range trustedOrigins {
		if err := csrf.AddTrustedOrigin(origin); err != nil {
			return nil, eris.Wrapf(err, "trust origin %q", origin)
		}
	}

	router := echo.New()
	// Limit first so unauthenticated floods (the public start endpoints write a row each) are throttled too.
	// shortcut: in-memory, per process, keyed by RemoteAddr; behind a reverse proxy set router.IPExtractor
	// to a trusted one (e.g. echo.ExtractIPFromXFFHeader), or every client shares the proxy's bucket.
	router.Use(middleware.RateLimiter(middleware.NewRateLimiterMemoryStore(ratePerIP)))
	router.Any("/api/*", echo.WrapHandler(authenticate(hivev1.NewAuthServiceClient(authConn), errs, mux)))

	return csrf.Handler(http.MaxBytesHandler(router, maxBodyBytes)), nil
}

type sessionKey struct{}

type tokenKey struct{}

// authenticate exchanges the session cookie for an identity token. A request without a valid session continues without
// a token: public methods accept it, all others answer 401.
func authenticate(auth hivev1.AuthServiceClient, errs errorWriter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()

		if cookie, err := r.Cookie(identity.SessionCookie); err == nil && cookie.Value != "" {
			ctx = context.WithValue(ctx, sessionKey{}, cookie.Value)

			resp, authErr := auth.Authenticate(ctx, &hivev1.AuthenticateRequest{})

			if authErr != nil && status.Code(authErr) != codes.Unauthenticated {
				errs.write(w, r, authErr)

				return
			}

			if authErr == nil {
				ctx = context.WithValue(ctx, tokenKey{}, resp.GetIdentityToken())
			}
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ForwardSession is the client interceptor that sends the session value. Only auth may see it.
func ForwardSession(
	ctx context.Context, method string, req, reply any,
	conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption,
) error {
	return invoke(forward(ctx, sessionKey{}, identity.SessionKey), method, req, reply, conn, opts...)
}

// ForwardIdentity is the client interceptor that sends the identity token.
func ForwardIdentity(
	ctx context.Context, method string, req, reply any,
	conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption,
) error {
	return invoke(forward(ctx, tokenKey{}, identity.TokenKey), method, req, reply, conn, opts...)
}

func forward(ctx context.Context, contextKey any, metadataKey string) context.Context {
	if value, ok := ctx.Value(contextKey).(string); ok {
		return metadata.AppendToOutgoingContext(ctx, metadataKey, value)
	}

	return ctx
}
