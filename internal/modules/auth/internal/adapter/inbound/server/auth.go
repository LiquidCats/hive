// Package server is the gRPC adapter of the auth module.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/LiquidCats/libraries/logger"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/rotisserie/eris"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/ports"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

const (
	setCookieHeader = "set-cookie"

	statusActive          = "active"
	statusPendingApproval = "pending_approval"
)

var _ hivev1.AuthServiceServer = (*Auth)(nil)

// Auth serves sign-in and sessions.
type Auth struct {
	hivev1.UnimplementedAuthServiceServer

	auth       ports.Auth
	signer     *identity.Signer
	log        logger.Logger
	sessionTTL time.Duration
}

func NewAuth(auth ports.Auth, signer *identity.Signer, log logger.Logger, sessionTTL time.Duration) *Auth {
	return &Auth{
		UnimplementedAuthServiceServer: hivev1.UnimplementedAuthServiceServer{},

		auth:       auth,
		signer:     signer,
		log:        log,
		sessionTTL: sessionTTL,
	}
}

// CreateChallenge implements [hivev1.AuthServiceServer].
func (s *Auth) CreateChallenge(
	ctx context.Context,
	req *hivev1.CreateChallengeRequest,
) (*hivev1.CreateChallengeResponse, error) {
	creation, err := s.auth.BeginRegistration(ctx, values.Username(req.GetUsername()))
	if err != nil {
		return nil, fail(s.log, err)
	}

	options, err := toStruct(creation)
	if err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.CreateChallengeResponse{Options: options}, nil
}

// CreateChallengeOut implements [hivev1.AuthServiceServer].
func (s *Auth) CreateChallengeOut(
	ctx context.Context,
	req *hivev1.CreateChallengeOutRequest,
) (*hivev1.CreateChallengeOutResponse, error) {
	payload, err := protojson.Marshal(req.GetCredential())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	resp, err := protocol.ParseCredentialCreationResponseBytes(payload)
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	token, err := s.auth.FinishRegistration(ctx, resp)
	if eris.Is(err, domainerrors.ErrApprovalPending) {
		return &hivev1.CreateChallengeOutResponse{Status: statusPendingApproval}, nil
	}

	if err != nil {
		return nil, fail(s.log, err)
	}

	if err = s.setSession(ctx, token, int(s.sessionTTL.Seconds())); err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.CreateChallengeOutResponse{Status: statusActive}, nil
}

// LoginChallenge implements [hivev1.AuthServiceServer].
func (s *Auth) LoginChallenge(
	ctx context.Context,
	_ *hivev1.LoginChallengeRequest,
) (*hivev1.LoginChallengeResponse, error) {
	assertion, err := s.auth.BeginLogin(ctx)
	if err != nil {
		return nil, fail(s.log, err)
	}

	options, err := toStruct(assertion)
	if err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.LoginChallengeResponse{Options: options}, nil
}

// LoginChallengeOut implements [hivev1.AuthServiceServer].
func (s *Auth) LoginChallengeOut(
	ctx context.Context,
	req *hivev1.LoginChallengeOutRequest,
) (*hivev1.LoginChallengeOutResponse, error) {
	payload, err := protojson.Marshal(req.GetCredential())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	resp, err := protocol.ParseCredentialRequestResponseBytes(payload)
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	token, err := s.auth.FinishLogin(ctx, resp)
	if err != nil {
		return nil, fail(s.log, err)
	}

	if err = s.setSession(ctx, token, int(s.sessionTTL.Seconds())); err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.LoginChallengeOutResponse{}, nil
}

// GetSession implements [hivev1.AuthServiceServer].
func (s *Auth) GetSession(ctx context.Context, _ *hivev1.GetSessionRequest) (*hivev1.GetSessionResponse, error) {
	user, err := s.auth.Session(ctx, sessionValue(ctx))
	if err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.GetSessionResponse{
		Id:       user.ID.String(),
		Username: user.Name.String(),
		Role:     user.Role.String(),
	}, nil
}

// Logout implements [hivev1.AuthServiceServer].
func (s *Auth) Logout(ctx context.Context, _ *hivev1.LogoutRequest) (*hivev1.LogoutResponse, error) {
	if session := sessionValue(ctx); session != "" {
		if err := s.auth.Logout(ctx, session); err != nil {
			return nil, fail(s.log, err)
		}
	}

	if err := s.setSession(ctx, "", -1); err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.LogoutResponse{}, nil
}

// Authenticate implements [hivev1.AuthServiceServer].
func (s *Auth) Authenticate(ctx context.Context, _ *hivev1.AuthenticateRequest) (*hivev1.AuthenticateResponse, error) {
	user, err := s.auth.Session(ctx, sessionValue(ctx))
	if err != nil {
		return nil, fail(s.log, err)
	}

	token, err := s.signer.Sign(identity.Identity{UserID: user.ID, Role: user.Role})
	if err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.AuthenticateResponse{IdentityToken: token}, nil
}

// setSession sends the session cookie to the browser through the gateway; maxAge -1 deletes it.
func (s *Auth) setSession(ctx context.Context, token string, maxAge int) error {
	cookie := http.Cookie{
		Name:     identity.SessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}

	return eris.Wrap(grpc.SetHeader(ctx, metadata.Pairs(setCookieHeader, cookie.String())), "set session cookie")
}

// sessionValue is the cookie value the gateway passed on; "" if there is none.
func sessionValue(ctx context.Context) string {
	if session := metadata.ValueFromIncomingContext(ctx, identity.SessionKey); len(session) == 1 {
		return session[0]
	}

	return ""
}

// toStruct keeps the exact JSON go-webauthn produces.
func toStruct(v any) (*structpb.Struct, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, eris.Wrap(err, "marshal webauthn options")
	}

	options := new(structpb.Struct)

	return options, eris.Wrap(protojson.Unmarshal(payload, options), "convert webauthn options")
}
