package server_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LiquidCats/libraries/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/modules/gateway/internal/server"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

// brokenAuth fails every session check with err.
type brokenAuth struct {
	hivev1.UnimplementedAuthServiceServer

	err error
}

func (a brokenAuth) Authenticate(context.Context, *hivev1.AuthenticateRequest) (*hivev1.AuthenticateResponse, error) {
	return nil, a.err
}

func listen(t *testing.T) net.Listener {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	return lis
}

func dial(t *testing.T, addr string, interceptors ...grpc.UnaryClientInterceptor) *grpc.ClientConn {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithChainUnaryInterceptor(interceptors...))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// A failing service must not look like a missing session, and its details must not reach the browser.
func TestServiceFailures(t *testing.T) {
	t.Parallel()

	const unavailable = `{"code":"unavailable","message":"Service is not available, try again"}`

	tests := []struct {
		name       string
		err        error // nil: nothing listens
		session    bool
		wantStatus int
		wantBody   string
	}{
		{name: "auth is down, with a session", session: true, wantStatus: http.StatusServiceUnavailable, wantBody: unavailable},
		{name: "reconciler is down, without a session", wantStatus: http.StatusServiceUnavailable, wantBody: unavailable},
		{name: "auth is slow", err: status.Error(codes.DeadlineExceeded, "10.0.0.7"), session: true,
			wantStatus: http.StatusServiceUnavailable, wantBody: unavailable},
		{name: "auth fails", err: status.Error(codes.Internal, "10.0.0.7"), session: true,
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"code":"internal_error","message":"Something went wrong"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			closed, auth := listen(t), listen(t)
			require.NoError(t, closed.Close())

			if tt.err == nil {
				require.NoError(t, auth.Close())
			} else {
				srv := grpc.NewServer()
				hivev1.RegisterAuthServiceServer(srv, brokenAuth{err: tt.err})

				go func() { _ = srv.Serve(auth) }()

				t.Cleanup(srv.Stop)
			}

			var log bytes.Buffer

			handler, err := server.New(t.Context(), logger.NewSlogAdapter(&log),
				dial(t, auth.Addr().String()), dial(t, closed.Addr().String()), nil)
			require.NoError(t, err)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/nodes", nil)
			if tt.session {
				req.AddCookie(&http.Cookie{Name: "session", Value: "secret-session"})
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.JSONEq(t, tt.wantBody, rec.Body.String())
			assert.Contains(t, log.String(), "request failed")
			assert.NotContains(t, log.String(), "secret-session")
		})
	}
}

func TestRateLimit(t *testing.T) {
	t.Parallel()

	conn := dial(t, "127.0.0.1:1")
	handler, err := server.New(t.Context(), logger.NewSlogAdapter(&bytes.Buffer{}), conn, conn, nil)
	require.NoError(t, err)

	limited := false

	for range 50 {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/nothing", nil))
		limited = limited || rec.Code == http.StatusTooManyRequests
	}

	assert.True(t, limited)
}

func TestNew_InvalidOrigin(t *testing.T) {
	t.Parallel()

	conn := dial(t, "127.0.0.1:1")

	_, err := server.New(t.Context(), logger.NewSlogAdapter(&bytes.Buffer{}), conn, conn, []string{"not an origin"})

	assert.Error(t, err)
}

// services accepts every session as the token "signed" and records what each service receives.
type services struct {
	hivev1.UnimplementedAuthServiceServer
	hivev1.UnimplementedNodeServiceServer

	received chan metadata.MD
}

func (services) Authenticate(context.Context, *hivev1.AuthenticateRequest) (*hivev1.AuthenticateResponse, error) {
	return &hivev1.AuthenticateResponse{IdentityToken: "signed"}, nil
}

func (s services) GetSession(ctx context.Context, _ *hivev1.GetSessionRequest) (*hivev1.GetSessionResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.received <- md

	return &hivev1.GetSessionResponse{}, nil
}

func (s services) ListNodes(ctx context.Context, _ *hivev1.ListNodesRequest) (*hivev1.ListNodesResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.received <- md

	return &hivev1.ListNodesResponse{}, nil
}

func TestForwarding(t *testing.T) {
	t.Parallel()

	received := make(chan metadata.MD, 1)
	srv, lis := grpc.NewServer(), listen(t)
	hivev1.RegisterAuthServiceServer(srv, services{received: received})
	hivev1.RegisterNodeServiceServer(srv, services{received: received})

	go func() { _ = srv.Serve(lis) }()

	t.Cleanup(srv.Stop)

	addr := lis.Addr().String()
	handler, err := server.New(t.Context(), logger.NewSlogAdapter(&bytes.Buffer{}),
		dial(t, addr, server.ForwardSession, server.ForwardIdentity), dial(t, addr, server.ForwardIdentity), nil)
	require.NoError(t, err)

	tests := []struct {
		path        string
		wantSession []string
	}{
		{path: "/api/auth/session", wantSession: []string{"secret-session"}},
		{path: "/api/nodes"}, // the reconciler never sees the session
	}

	for _, tt := range tests {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, nil)
		req.AddCookie(&http.Cookie{Name: "session", Value: "secret-session"})
		req.Header.Set(identity.TokenKey, "forged")
		req.Header.Set("Grpc-Metadata-"+identity.TokenKey, "forged")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		md := <-received
		assert.Equal(t, []string{"signed"}, md.Get(identity.TokenKey), tt.path)
		assert.Equal(t, tt.wantSession, md.Get(identity.SessionKey), tt.path)

		if tt.wantSession == nil {
			assert.NotContains(t, fmt.Sprint(md), "secret-session", tt.path)
		}
	}
}
