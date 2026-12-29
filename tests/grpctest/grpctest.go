// Package grpctest runs gRPC services in memory behind the interceptors of the real servers.
package grpctest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net"
	"testing"
	"uuid"

	"github.com/LiquidCats/libraries/logger"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/validation"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/pkg/clock"
)

const bufSize = 1 << 20

// Server is a running in-memory gRPC server.
type Server struct {
	Conn   *grpc.ClientConn
	Signer *identity.Signer
}

// Signer returns a signer with a fixed key; tests never depend on its value.
func Signer(t *testing.T) *identity.Signer {
	t.Helper()

	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	signer, err := identity.NewSigner(base64.StdEncoding.EncodeToString(seed), clock.New())
	require.NoError(t, err)

	return signer
}

// Serve starts the attached services with the access rules.
func Serve(t *testing.T, rules identity.Rules, attach func(grpc.ServiceRegistrar)) *Server {
	t.Helper()

	signer := Signer(t)
	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(
		identity.Interceptor(signer.Verifier(), rules),
		validation.Interceptor(logger.NewSlogAdapter(t.Output())),
	))
	attach(srv)

	lis := bufconn.Listen(bufSize)

	go func() { _ = srv.Serve(lis) }()

	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return &Server{Conn: conn, Signer: signer}
}

// As returns a context whose calls come from the user with the role.
func (s *Server) As(t *testing.T, id values.UserID, role values.Role) context.Context {
	t.Helper()

	token, err := s.Signer.Sign(identity.Identity{UserID: id, Role: role})
	require.NoError(t, err)

	return metadata.AppendToOutgoingContext(t.Context(), identity.TokenKey, token)
}

// AsRole is [Server.As] for a user nobody else refers to.
func (s *Server) AsRole(t *testing.T, role values.Role) context.Context {
	t.Helper()

	return s.As(t, uuid.NewV7(), role)
}

// Result is what an API client sees of a gRPC result: the HTTP status, the error code and the message.
func Result(err error) (int, string, string) {
	st := status.Convert(err)

	return runtime.HTTPStatusFromCode(st.Code()), rpcerr.Reason(err), st.Message()
}
