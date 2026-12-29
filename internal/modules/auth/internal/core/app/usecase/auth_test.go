package app_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	kernelvalues "github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	app "github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/auth/tests/mocks"
	"github.com/LiquidCats/hive/tests/mocks/kernelmocks"
)

const sessionTTL = time.Hour

var errBoom = errors.New("boom")

// tokenHash is what the session queries must receive for the raw token "token".
var tokenHash = func() string {
	sum := sha256.Sum256([]byte("token"))

	return hex.EncodeToString(sum[:])
}()

type AuthSuite struct {
	suite.Suite

	queries *mocks.MockQuerier
	clock   *kernelmocks.MockClock

	now  time.Time
	auth *app.Auth
}

func TestAuthSuite(t *testing.T) {
	suite.Run(t, new(AuthSuite))
}

func (s *AuthSuite) SetupTest() {
	s.queries = mocks.NewMockQuerier(s.T())
	s.clock = kernelmocks.NewMockClock(s.T())
	s.now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	wn, err := webauthn.New(&webauthn.Config{
		RPDisplayName: "Hive",
		RPID:          "hive.test",
		RPOrigins:     []string{"https://hive.test"},
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true},
			Registration: webauthn.TimeoutConfig{Enforce: true},
		},
	})
	s.Require().NoError(err)

	s.auth = app.NewAuth(wn, s.queries, mocks.NewMockTxManager(s.T()), s.clock, sessionTTL)
}

func (s *AuthSuite) TestBeginRegistration_InvalidUsername() {
	_, err := s.auth.BeginRegistration(s.T().Context(), "a b")

	s.ErrorIs(err, domainerrors.ErrInvalidUsername)
}

func (s *AuthSuite) TestBeginRegistration_UsernameTaken() {
	s.queries.EXPECT().GetUserByName(mock.Anything, "alice").
		Return(database.User{}, nil).Once()

	_, err := s.auth.BeginRegistration(s.T().Context(), " Alice ")

	s.ErrorIs(err, domainerrors.ErrUsernameTaken)
}

func (s *AuthSuite) TestBeginRegistration_QueryError() {
	s.queries.EXPECT().GetUserByName(mock.Anything, "alice").Return(database.User{}, errBoom).Once()

	_, err := s.auth.BeginRegistration(s.T().Context(), "alice")

	s.Require().ErrorIs(err, errBoom)
	s.Require().NotErrorIs(err, domainerrors.ErrUsernameTaken)
}

func (s *AuthSuite) TestBeginRegistration_CreateCeremonyError() {
	s.queries.EXPECT().GetUserByName(mock.Anything, "alice").
		Return(database.User{}, sql.ErrNoRows).Once()
	s.queries.EXPECT().DeleteStaleCeremonies(mock.Anything).Return(nil).Once()
	s.queries.EXPECT().CreateCeremony(mock.Anything, mock.Anything).Return(errBoom).Once()

	_, err := s.auth.BeginRegistration(s.T().Context(), "alice")

	s.ErrorIs(err, errBoom)
}

func (s *AuthSuite) TestBeginRegistration_Success() {
	s.queries.EXPECT().GetUserByName(mock.Anything, "alice").
		Return(database.User{}, sql.ErrNoRows).Once()

	var stored database.CreateCeremonyParams
	s.queries.EXPECT().DeleteStaleCeremonies(mock.Anything).Return(nil).Once()
	s.queries.EXPECT().CreateCeremony(mock.Anything, mock.MatchedBy(func(c database.CreateCeremonyParams) bool {
		return c.Type == "registration" && c.Username == "alice"
	})).RunAndReturn(func(_ context.Context, c database.CreateCeremonyParams) error {
		stored = c

		return nil
	}).Once()

	creation, err := s.auth.BeginRegistration(s.T().Context(), " ALICE ")

	s.Require().NoError(err)
	s.Equal("alice", creation.Response.User.Name)
	s.Equal(creation.Response.Challenge.String(), stored.Challenge)

	var session webauthn.SessionData
	s.Require().NoError(json.Unmarshal([]byte(stored.Session), &session))
	s.Equal(stored.Challenge, session.Challenge)
	s.Len(session.UserID, len(kernelvalues.UserID{}))
}

func (s *AuthSuite) TestBeginLogin_CreateCeremonyError() {
	s.queries.EXPECT().DeleteStaleCeremonies(mock.Anything).Return(nil).Once()
	s.queries.EXPECT().CreateCeremony(mock.Anything, mock.Anything).Return(errBoom).Once()

	_, err := s.auth.BeginLogin(s.T().Context())

	s.ErrorIs(err, errBoom)
}

func (s *AuthSuite) TestBeginLogin_PurgeError() {
	s.queries.EXPECT().DeleteStaleCeremonies(mock.Anything).Return(errBoom).Once()

	_, err := s.auth.BeginLogin(s.T().Context())

	s.ErrorIs(err, errBoom)
}

func (s *AuthSuite) TestBeginLogin_Success() {
	s.queries.EXPECT().DeleteStaleCeremonies(mock.Anything).Return(nil).Once()
	s.queries.EXPECT().CreateCeremony(mock.Anything, mock.MatchedBy(func(c database.CreateCeremonyParams) bool {
		return c.Type == "login" && c.Username == "" && c.Challenge != ""
	})).Return(nil).Once()

	assertion, err := s.auth.BeginLogin(s.T().Context())

	s.Require().NoError(err)
	s.NotEmpty(assertion.Response.Challenge)
}

func (s *AuthSuite) TestFinishRegistration_TakeCeremonyError() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").Return(database.Ceremony{}, sql.ErrNoRows).Once()

	_, err := s.auth.FinishRegistration(s.T().Context(), creationData())

	s.ErrorIs(err, domainerrors.ErrCeremonyNotFound)
}

func (s *AuthSuite) TestFinishRegistration_WrongCeremonyType() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").
		Return(database.Ceremony{Type: "login"}, nil).Once()

	_, err := s.auth.FinishRegistration(s.T().Context(), creationData())

	s.ErrorIs(err, domainerrors.ErrCeremonyNotFound)
}

func (s *AuthSuite) TestFinishRegistration_SessionUserIDNotUUID() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").Return(database.Ceremony{
		Type:    "registration",
		Session: s.session(webauthn.SessionData{Challenge: "challenge", UserID: []byte("short")}),
	}, nil).Once()

	_, err := s.auth.FinishRegistration(s.T().Context(), creationData())

	s.Require().Error(err)
	s.NotErrorIs(err, domainerrors.ErrVerification)
}

func (s *AuthSuite) TestFinishRegistration_VerificationFails() {
	id := uuid.NewV7()
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").Return(database.Ceremony{
		Type:     "registration",
		Username: "alice",
		Session:  s.session(webauthn.SessionData{Challenge: "other", UserID: id[:]}),
	}, nil).Once()

	_, err := s.auth.FinishRegistration(s.T().Context(), creationData())

	s.ErrorIs(err, domainerrors.ErrVerification)
}

func (s *AuthSuite) TestFinishLogin_TakeCeremonyError() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").Return(database.Ceremony{}, errBoom).Once()

	_, err := s.auth.FinishLogin(s.T().Context(), assertionData())

	s.ErrorIs(err, errBoom)
}

func (s *AuthSuite) TestFinishLogin_WrongCeremonyType() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").
		Return(database.Ceremony{Type: "registration"}, nil).Once()

	_, err := s.auth.FinishLogin(s.T().Context(), assertionData())

	s.ErrorIs(err, domainerrors.ErrCeremonyNotFound)
}

func (s *AuthSuite) TestFinishLogin_BrokenSession() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").
		Return(database.Ceremony{Type: "login", Session: "{"}, nil).Once()

	_, err := s.auth.FinishLogin(s.T().Context(), assertionData())

	s.Require().Error(err)
	s.NotErrorIs(err, domainerrors.ErrVerification)
}

func (s *AuthSuite) TestFinishLogin_VerificationFails() {
	s.queries.EXPECT().TakeCeremonyByChallenge(mock.Anything, "challenge").Return(database.Ceremony{
		Type:    "login",
		Session: s.session(webauthn.SessionData{Challenge: "other"}),
	}, nil).Once()

	_, err := s.auth.FinishLogin(s.T().Context(), assertionData())

	s.ErrorIs(err, domainerrors.ErrVerification)
}

func (s *AuthSuite) TestSession_Errors() {
	for stored, want := range map[error]error{sql.ErrNoRows: domainerrors.ErrUnauthenticated, errBoom: errBoom} {
		s.Run(stored.Error(), func() {
			s.queries.EXPECT().GetSessionUser(mock.Anything, tokenHash).Return(database.GetSessionUserRow{}, stored).Once()

			_, err := s.auth.Session(s.T().Context(), "token")

			s.ErrorIs(err, want)
		})
	}
}

func (s *AuthSuite) TestSession_DisabledUser() {
	s.queries.EXPECT().GetSessionUser(mock.Anything, tokenHash).Return(database.GetSessionUserRow{
		User: database.User{DisabledAt: sql.NullTime{Valid: true}}, ExpiresAt: s.now.Add(time.Minute).Unix(),
	}, nil).Once()

	_, err := s.auth.Session(s.T().Context(), "token")

	s.ErrorIs(err, domainerrors.ErrUnauthenticated)
}

func (s *AuthSuite) TestSession_Expired() {
	s.queries.EXPECT().GetSessionUser(mock.Anything, tokenHash).
		Return(database.GetSessionUserRow{ExpiresAt: s.now.Unix()}, nil).Once()
	s.clock.EXPECT().Now().Return(s.now).Once()

	_, err := s.auth.Session(s.T().Context(), "token")

	s.ErrorIs(err, domainerrors.ErrUnauthenticated)
}

func (s *AuthSuite) TestSession_Valid() {
	id := uuid.NewV7()
	s.queries.EXPECT().GetSessionUser(mock.Anything, tokenHash).Return(database.GetSessionUserRow{
		User:      database.User{ID: id, Name: "alice", Role: "admin", CreatedAt: s.now},
		ExpiresAt: s.now.Add(time.Second).Unix(),
	}, nil).Once()
	s.clock.EXPECT().Now().Return(s.now).Once()

	got, err := s.auth.Session(s.T().Context(), "token")

	s.Require().NoError(err)
	s.Equal(&entities.User{ID: id, Name: "alice", Role: kernelvalues.RoleAdmin, CreatedAt: s.now}, got)
}

func (s *AuthSuite) TestLogout_HashesToken() {
	s.queries.EXPECT().DeleteSession(mock.Anything, tokenHash).Return(nil).Once()

	s.NoError(s.auth.Logout(s.T().Context(), "token"))
}

func (s *AuthSuite) TestLogout_QueryError() {
	s.queries.EXPECT().DeleteSession(mock.Anything, tokenHash).Return(errBoom).Once()

	s.ErrorIs(s.auth.Logout(s.T().Context(), "token"), errBoom)
}

// session is the text a ceremony stores.
func (s *AuthSuite) session(data webauthn.SessionData) string {
	text, err := json.Marshal(data)
	s.Require().NoError(err)

	return string(text)
}

func creationData() *protocol.ParsedCredentialCreationData {
	var data protocol.ParsedCredentialCreationData
	data.Response.CollectedClientData.Challenge = "challenge"

	return &data
}

func assertionData() *protocol.ParsedCredentialAssertionData {
	var data protocol.ParsedCredentialAssertionData
	data.Response.CollectedClientData.Challenge = "challenge"

	return &data
}
