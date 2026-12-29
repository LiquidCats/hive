package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"time"
	"uuid"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/rotisserie/eris"

	kernelports "github.com/LiquidCats/hive/internal/kernel/ports"
	"github.com/LiquidCats/hive/internal/kernel/sqlerr"
	kernelvalues "github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/ports"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/values"
)

var _ ports.Auth = (*Auth)(nil)

type Auth struct {
	authn *webauthn.WebAuthn

	queries database.Querier
	tx      ports.TxManager

	clock      kernelports.Clock
	sessionTTL time.Duration
}

func NewAuth(
	authn *webauthn.WebAuthn,
	queries database.Querier,
	tx ports.TxManager,
	clock kernelports.Clock,
	sessionTTL time.Duration,
) *Auth {
	return &Auth{
		authn: authn,

		queries: queries,
		tx:      tx,

		clock:      clock,
		sessionTTL: sessionTTL,
	}
}

// BeginRegistration implements [ports.Auth].
func (a *Auth) BeginRegistration(
	ctx context.Context,
	username kernelvalues.Username,
) (*protocol.CredentialCreation, error) {
	if !username.IsValid() {
		return nil, domainerrors.ErrInvalidUsername
	}

	username = username.Normalized()

	switch _, err := a.queries.GetUserByName(ctx, username.String()); {
	case err == nil:
		return nil, domainerrors.ErrUsernameTaken
	case !eris.Is(err, sql.ErrNoRows):
		return nil, eris.Wrap(err, "get user by name")
	}

	user := entities.User{
		ID:   uuid.NewV7(),
		Name: username,
	}

	// The user is only persisted in FinishRegistration; its ID travels in the session.
	// A discoverable credential lets login skip the username.
	// UV required: go-webauthn only checks the UV flag when the session demands it.
	creation, session, err := a.authn.BeginRegistration(
		user,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		}),
	)
	if err != nil {
		return nil, eris.Wrap(err, "begin registration")
	}

	err = a.saveCeremony(ctx, entities.Ceremony{
		ID:       uuid.NewV7(),
		Type:     values.CeremonyTypeRegistration,
		Username: username,
		Session:  *session,
	})
	if err != nil {
		return nil, eris.Wrap(err, "save ceremony")
	}

	return creation, nil
}

// FinishRegistration implements [ports.Auth].
func (a *Auth) FinishRegistration(ctx context.Context, resp *protocol.ParsedCredentialCreationData) (string, error) {
	ceremony, err := a.takeCeremony(ctx, resp.Response.CollectedClientData.Challenge, values.CeremonyTypeRegistration)
	if err != nil {
		return "", err
	}

	if len(ceremony.Session.UserID) != len(kernelvalues.UserID{}) {
		return "", eris.New("session user id is not a uuid")
	}

	user := entities.User{
		ID:   kernelvalues.UserID(ceremony.Session.UserID),
		Name: ceremony.Username,
	}

	credential, err := a.authn.CreateCredential(user, ceremony.Session, resp)
	if err != nil {
		return "", eris.Wrap(domainerrors.ErrVerification, err.Error())
	}

	user.Credentials = []webauthn.Credential{*credential}

	stored, err := a.createUser(ctx, user)
	if err != nil {
		return "", eris.Wrap(err, "create user")
	}

	if stored.Disabled {
		return "", domainerrors.ErrApprovalPending
	}

	return a.newSession(ctx, stored.ID)
}

// BeginLogin implements [ports.Auth].
func (a *Auth) BeginLogin(ctx context.Context) (*protocol.CredentialAssertion, error) {
	assertion, session, err := a.authn.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, eris.Wrap(err, "begin login")
	}

	err = a.saveCeremony(ctx, entities.Ceremony{
		ID:      uuid.NewV7(),
		Type:    values.CeremonyTypeLogin,
		Session: *session,
	})
	if err != nil {
		return nil, eris.Wrap(err, "save ceremony")
	}

	return assertion, nil
}

// FinishLogin implements [ports.Auth].
func (a *Auth) FinishLogin(ctx context.Context, resp *protocol.ParsedCredentialAssertionData) (string, error) {
	ceremony, err := a.takeCeremony(ctx, resp.Response.CollectedClientData.Challenge, values.CeremonyTypeLogin)
	if err != nil {
		return "", err
	}

	var user *entities.User

	// The authenticator names its user via userHandle, which is the user ID set at registration.
	// Disabled users are returned too: their state is only revealed after the signature checks out.
	findUser := func(_, userHandle []byte) (webauthn.User, error) {
		if len(userHandle) != len(kernelvalues.UserID{}) {
			return nil, domainerrors.ErrUserNotFound
		}

		var findErr error

		user, findErr = a.getUser(ctx, kernelvalues.UserID(userHandle))
		if findErr != nil {
			return nil, findErr
		}

		return user, nil
	}

	_, credential, err := a.authn.ValidatePasskeyLogin(findUser, ceremony.Session, resp)
	if err != nil {
		return "", eris.Wrap(domainerrors.ErrVerification, err.Error())
	}

	if credential.Authenticator.CloneWarning {
		return "", eris.Wrap(domainerrors.ErrVerification, "sign counter went backwards, authenticator may be cloned")
	}

	// Persist the new sign counter / flags so cloned authenticators are detectable.
	val, err := json.Marshal(*credential)
	if err != nil {
		return "", eris.Wrap(err, "marshal credential")
	}

	err = a.queries.UpdateCredential(ctx, database.UpdateCredentialParams{
		Credential:   string(val),
		CredentialID: credentialKey(*credential),
	})
	if err != nil {
		return "", eris.Wrap(err, "update credential")
	}

	if user.Disabled {
		return "", domainerrors.ErrApprovalPending
	}

	return a.newSession(ctx, user.ID)
}

// Session implements [ports.Auth].
func (a *Auth) Session(ctx context.Context, token string) (*entities.User, error) {
	row, err := a.queries.GetSessionUser(ctx, hashToken(token))
	if err != nil {
		if eris.Is(err, sql.ErrNoRows) {
			return nil, domainerrors.ErrUnauthenticated
		}

		return nil, eris.Wrap(err, "get session user")
	}

	user := toUser(row.User)

	// Disabling deletes sessions too; this also covers one created concurrently.
	if user.Disabled || !a.clock.Now().Before(time.Unix(row.ExpiresAt, 0)) {
		return nil, domainerrors.ErrUnauthenticated
	}

	return &user, nil
}

// Logout implements [ports.Auth].
func (a *Auth) Logout(ctx context.Context, token string) error {
	return eris.Wrap(a.queries.DeleteSession(ctx, hashToken(token)), "delete session")
}

// takeCeremony consumes the ceremony for the challenge the client echoed back; a challenge can only be used once.
func (a *Auth) takeCeremony(
	ctx context.Context,
	challenge string,
	ceremonyType values.CeremonyType,
) (*entities.Ceremony, error) {
	row, err := a.queries.TakeCeremonyByChallenge(ctx, challenge)
	if err != nil {
		if eris.Is(err, sql.ErrNoRows) {
			return nil, domainerrors.ErrCeremonyNotFound
		}

		return nil, eris.Wrap(err, "take ceremony")
	}

	if row.Type != ceremonyType.String() {
		return nil, domainerrors.ErrCeremonyNotFound
	}

	ceremony := entities.Ceremony{ID: row.ID, Type: ceremonyType, Username: kernelvalues.Username(row.Username)}

	err = json.Unmarshal([]byte(row.Session), &ceremony.Session)
	if err != nil {
		return nil, eris.Wrap(err, "unmarshal ceremony session")
	}

	return &ceremony, nil
}

func (a *Auth) saveCeremony(ctx context.Context, ceremony entities.Ceremony) error {
	val, err := json.Marshal(ceremony.Session)
	if err != nil {
		return eris.Wrap(err, "marshal session")
	}

	if err = a.queries.DeleteStaleCeremonies(ctx); err != nil {
		return eris.Wrap(err, "delete stale ceremonies")
	}

	err = a.queries.CreateCeremony(ctx, database.CreateCeremonyParams{
		ID:        ceremony.ID,
		Challenge: ceremony.Session.Challenge,
		Type:      ceremony.Type.String(),
		Username:  ceremony.Username.String(),
		Session:   string(val),
	})

	return eris.Wrap(err, "create ceremony")
}

// createUser stores the user with its credentials atomically and returns the stored user:
// the first user is the active owner, later ones are users, disabled until approved.
func (a *Auth) createUser(ctx context.Context, user entities.User) (*entities.User, error) {
	var stored entities.User

	err := a.tx.Transactional(ctx, func(ctx context.Context, queries database.Querier) error {
		row, err := queries.CreateUser(ctx, database.CreateUserParams{ID: user.ID, Name: user.Name.String()})
		if err != nil {
			// The name check before the ceremony can race a concurrent registration; the UNIQUE index cannot.
			if sqlerr.IsUnique(err) {
				return domainerrors.ErrUsernameTaken
			}

			return eris.Wrap(err, "insert user")
		}

		stored = toUser(row)

		for _, credential := range user.Credentials {
			val, marshalErr := json.Marshal(credential)
			if marshalErr != nil {
				return eris.Wrap(marshalErr, "marshal credential")
			}

			err = queries.CreateCredential(ctx, database.CreateCredentialParams{
				ID:           uuid.NewV7(),
				UserID:       user.ID,
				CredentialID: credentialKey(credential),
				Credential:   string(val),
			})
			if err != nil {
				return eris.Wrap(err, "insert credential")
			}
		}

		return nil
	})
	if err != nil {
		return nil, eris.Wrap(err, "create user with credentials")
	}

	return &stored, nil
}

// getUser returns the user with its active credentials.
func (a *Auth) getUser(ctx context.Context, id kernelvalues.UserID) (*entities.User, error) {
	row, err := a.queries.GetUserByID(ctx, id)
	if err != nil {
		if eris.Is(err, sql.ErrNoRows) {
			return nil, domainerrors.ErrUserNotFound
		}

		return nil, eris.Wrap(err, "get user by id")
	}

	credentials, err := a.queries.ListActiveCredentialsByUser(ctx, id)
	if err != nil {
		return nil, eris.Wrap(err, "list credentials by user")
	}

	user := toUser(row)
	user.Credentials = make([]webauthn.Credential, len(credentials))

	for i, credential := range credentials {
		err = json.Unmarshal([]byte(credential.Credential), &user.Credentials[i])
		if err != nil {
			return nil, eris.Wrap(err, "unmarshal credential")
		}
	}

	return &user, nil
}

// newSession returns a random token; only its hash is stored, so a database leak yields no usable cookies.
func (a *Auth) newSession(ctx context.Context, userID kernelvalues.UserID) (string, error) {
	token := rand.Text()

	err := a.queries.DeleteExpiredSessions(ctx)
	if err != nil {
		return "", eris.Wrap(err, "delete expired sessions")
	}

	err = a.queries.CreateSession(ctx, database.CreateSessionParams{
		TokenHash: hashToken(token),
		UserID:    userID,
		ExpiresAt: a.clock.Now().Add(a.sessionTTL).Unix(),
	})
	if err != nil {
		return "", eris.Wrap(err, "create session")
	}

	return token, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}

// credentialKey is how authenticators send the credential ID back on login.
func credentialKey(credential webauthn.Credential) string {
	return base64.RawURLEncoding.EncodeToString(credential.ID)
}
