package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/modules/auth"
	"github.com/LiquidCats/hive/internal/modules/reconciler"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func TestSignIn(t *testing.T) {
	h := start(t)

	// The first user owns the installation.
	alice, resp := h.signUp(t, "Alice")
	assert.JSONEq(t, `{"status":"active"}`, resp.body)

	session := resp.session()
	require.NotEmpty(t, session)
	assert.NotContains(t, resp.body, session)

	require.Len(t, resp.Cookies(), 1)
	cookie := resp.Cookies()[0]
	assert.True(t, cookie.HttpOnly)
	assert.True(t, cookie.Secure)
	assert.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
	assert.Equal(t, "/", cookie.Path)
	assert.Equal(t, 3600, cookie.MaxAge)

	resp = h.do(t, http.MethodGet, "/api/auth/session", session, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assert.JSONEq(t, `{"id":"`+alice.user()+`","username":"alice","role":"owner"}`, resp.body)

	// Usernames are normalized, so a differently cased name is the same user.
	resp = h.do(t, http.MethodPost, "/api/webauthn/register/start", "", map[string]string{"username": " ALICE "})
	assertError(t, resp, http.StatusConflict, "username_taken")

	assertion := alice.assert(t, h.startSignIn(t), flagUP|flagUV)
	resp = h.do(t, http.MethodPost, "/api/webauthn/login/finish", "", assertion)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assert.NotEmpty(t, resp.session())

	// A challenge is single use.
	resp = h.do(t, http.MethodPost, "/api/webauthn/login/finish", "", assertion)
	assertError(t, resp, http.StatusBadRequest, "ceremony_not_found")

	// The sign counter must grow; a stale one means a cloned authenticator.
	alice.counter = 0
	assertError(t, h.signIn(t, alice), http.StatusUnauthorized, "verification_failed")

	assertError(t, h.signIn(t, newAuthenticator(make([]byte, 16))), http.StatusUnauthorized, "verification_failed")

	// Signing out ends the session and clears the cookie, also for a session that is already gone.
	for range 2 {
		resp = h.do(t, http.MethodPost, "/api/auth/logout", session, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
		require.Len(t, resp.Cookies(), 1)
		assert.Empty(t, resp.Cookies()[0].Value)
		assert.Negative(t, resp.Cookies()[0].MaxAge)

		assertError(t, h.do(t, http.MethodGet, "/api/auth/session", session, nil), http.StatusUnauthorized, "unauthenticated")
	}

	assert.NotContains(t, h.logs.String(), session, "logs never contain the session value")
}

func TestSignIn_NeedsUserVerification(t *testing.T) {
	h := start(t)

	// A touch-only authenticator (UP without UV) cannot register...
	key, challenge := h.startSignUp(t, "alice")
	resp := h.do(t, http.MethodPost, "/api/webauthn/register/finish", "", key.attest(t, challenge, flagUP|flagAT))
	assertError(t, resp, http.StatusUnauthorized, "verification_failed")

	// ...nor sign in.
	key, _ = h.signUp(t, "alice")
	resp = h.do(t, http.MethodPost, "/api/webauthn/login/finish", "", key.assert(t, h.startSignIn(t), flagUP))
	assertError(t, resp, http.StatusUnauthorized, "verification_failed")
	assert.Empty(t, resp.session())
}

func TestSignUp_Conflicts(t *testing.T) {
	h := start(t)

	alice, _ := h.signUp(t, "alice")

	// Both sign-ups start while the name is free, so only the database can refuse the second one.
	first, firstChallenge := h.startSignUp(t, "bob")
	second, secondChallenge := h.startSignUp(t, "bob")

	finish := func(key *authenticator, challenge string) response {
		return h.do(t, http.MethodPost, "/api/webauthn/register/finish", "", key.attest(t, challenge, flagUP|flagUV|flagAT))
	}

	resp := finish(first, firstChallenge)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assertError(t, finish(second, secondChallenge), http.StatusConflict, "username_taken")

	// The user and the passkey are stored together: a passkey that is already known leaves no user behind.
	carol, challenge := h.startSignUp(t, "carol")
	carol.id = alice.id
	assertError(t, finish(carol, challenge), http.StatusInternalServerError, "internal_error")
	h.signUp(t, "carol")
}

func TestRolesAcrossServices(t *testing.T) {
	h := start(t)

	_, resp := h.signUp(t, "alice")
	owner := resp.session()

	// Later users wait for approval.
	bob, resp := h.signUp(t, "bob")
	assert.JSONEq(t, `{"status":"pending_approval"}`, resp.body)
	assert.Empty(t, resp.session())
	assertError(t, h.signIn(t, bob), http.StatusForbidden, "approval_pending")

	resp = h.do(t, http.MethodPost, "/api/users/"+bob.user()+"/enable", owner, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)

	resp = h.signIn(t, bob)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	session := resp.session()

	// A user reads the nodes, and sees numbers where JavaScript expects numbers.
	resp = h.do(t, http.MethodGet, "/api/nodes", session, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assert.JSONEq(t, `{"nodes":[{"id":"n1","hostname":"home","role":"manager","leader":false,"state":"",
		"availability":"","addr":"","engine":"","os":"","arch":"","nanoCpus":4000000000,"memoryBytes":8589934592}]}`, resp.body)

	assertError(t, h.do(t, http.MethodGet, "/api/nodes", "", nil), http.StatusUnauthorized, "unauthenticated")
	assertError(t, h.do(t, http.MethodGet, "/api/nodes/join", session, nil), http.StatusForbidden, "forbidden")
	assertError(t, h.do(t, http.MethodGet, "/api/users", session, nil), http.StatusForbidden, "forbidden")

	// A new role works at once, without signing in again.
	repository := map[string]any{"url": gitServer(t), "username": "u", "password": "hunter2", "insecure": true}
	assertError(t, h.do(t, http.MethodPost, "/api/repositories", session, repository), http.StatusForbidden, "forbidden")

	resp = h.do(t, http.MethodPost, "/api/users/"+bob.user()+"/role", owner, map[string]string{"role": "admin"})
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)

	resp = h.do(t, http.MethodPost, "/api/repositories", session, repository)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assert.Contains(t, resp.body, `"hasPassword":true`)

	id := resp.field(t, "id")
	require.NotEmpty(t, id)

	// An absent password keeps the stored one, "" clears it.
	delete(repository, "password")
	for _, want := range []bool{true, false} {
		resp = h.do(t, http.MethodPut, "/api/repositories/"+id, session, repository)
		require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)

		var updated struct {
			HasPassword bool `json:"hasPassword"`
		}
		require.NoError(t, json.Unmarshal([]byte(resp.body), &updated))
		assert.Equal(t, want, updated.HasPassword)

		repository["password"] = ""
	}

	resp = h.do(t, http.MethodGet, "/api/repositories", session, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assert.NotContains(t, resp.body, "nextCursor", "absent on the last page")

	assert.NotContains(t, h.logs.String(), "hunter2", "logs never contain a repository secret")

	// Disabling ends the sessions.
	resp = h.do(t, http.MethodPost, "/api/users/"+bob.user()+"/disable", owner, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	assertError(t, h.do(t, http.MethodGet, "/api/nodes", session, nil), http.StatusUnauthorized, "unauthenticated")
}

func TestGateway_Refuses(t *testing.T) {
	h := start(t)
	_, resp := h.signUp(t, "alice")
	owner := resp.session()

	// The gateway drops identity headers from the browser: with a session they change nothing, without one they do
	// not help. A forwarded header would make two tokens, and the service would answer 401.
	for _, name := range []string{identity.TokenKey, "Grpc-Metadata-" + identity.TokenKey} {
		resp = h.do(t, http.MethodGet, "/api/users", owner, nil, name, "forged")
		assert.Equal(t, http.StatusOK, resp.StatusCode, resp.body)
	}

	resp = h.do(t, http.MethodGet, "/api/auth/session", "", nil, "Grpc-Metadata-"+identity.SessionKey, owner)
	assertError(t, resp, http.StatusUnauthorized, "unauthenticated")

	// Both processes enforce the rules of the .proto files. Only that check names the field.
	for _, path := range []string{"/api/users/42/enable", "/api/nodes/N-1/role"} {
		method := http.MethodPost
		if strings.Contains(path, "nodes") {
			method = http.MethodPut
		}

		resp = h.do(t, method, path, owner, map[string]string{"role": "worker"})
		assertError(t, resp, http.StatusBadRequest, "bad_request")
		assert.Contains(t, resp.field(t, "message"), "id: ")
	}

	tests := []struct {
		name         string
		method, path string
		body         any
		headers      []string
		wantStatus   int
		wantCode     string // "" for bodies that do not come from the API
	}{
		{name: "malformed json", method: http.MethodPost, path: "/api/webauthn/register/start", body: "{",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "malformed credential", method: http.MethodPost, path: "/api/webauthn/register/finish", body: "{}",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "malformed assertion", method: http.MethodPost, path: "/api/webauthn/login/finish", body: "{",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "lookalike username", method: http.MethodPost, path: "/api/webauthn/register/start",
			body:       map[string]string{"username": "аdmin"}, // starts with a Cyrillic а
			wantStatus: http.StatusBadRequest, wantCode: "invalid_username"},
		{name: "body too large", method: http.MethodPost, path: "/api/webauthn/register/start",
			body:       map[string]string{"username": strings.Repeat("a", 65<<10)},
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "unknown route", method: http.MethodGet, path: "/api/nothing",
			wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "authenticate has no route", method: http.MethodPost, path: "/api/" + hivev1.AuthService_ServiceDesc.ServiceName + "/Authenticate",
			wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "wrong method", method: http.MethodDelete, path: "/api/users",
			wantStatus: http.StatusMethodNotAllowed, wantCode: "method_not_allowed"},
		{name: "cross-origin write", method: http.MethodPost, path: "/api/auth/logout",
			headers: []string{"Origin", "https://evil.test", "Sec-Fetch-Site", "cross-site"}, wantStatus: http.StatusForbidden},
		{name: "trusted origin", method: http.MethodPost, path: "/api/auth/logout",
			headers: []string{"Origin", origin, "Sec-Fetch-Site", "cross-site"}, wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp = h.do(t, tt.method, tt.path, "", tt.body, tt.headers...)

			if tt.wantCode == "" {
				assert.Equal(t, tt.wantStatus, resp.StatusCode, resp.body)

				return
			}

			assertError(t, resp, tt.wantStatus, tt.wantCode)
		})
	}
}

// A method without an access rule is refused at runtime. This finds it before that, and finds rules without a method.
func TestEveryMethodHasOneAccessRule(t *testing.T) {
	t.Parallel()

	rules := map[string]int{}
	for _, process := range []identity.Rules{auth.Rules(), reconciler.Rules()} {
		for method := range process {
			rules[method]++
		}
	}

	methods := map[string]int{}
	protoregistry.GlobalFiles.RangeFilesByPackage("hive.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				methods["/"+string(service.FullName())+"/"+string(service.Methods().Get(j).Name())]++
			}
		}

		return true
	})

	assert.NotEmpty(t, methods)
	assert.Equal(t, methods, rules)
}

// gitServer is an empty git repository.
func gitServer(t *testing.T) string {
	t.Helper()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = w.Write([]byte("001e# service=git-upload-pack\n00000000"))
	}))
	t.Cleanup(srv.Close)

	return srv.URL + "/r.git"
}
