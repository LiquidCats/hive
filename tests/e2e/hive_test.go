// Package e2e_test runs the three processes of Hive in one test binary and talks to them like a browser.
package e2e_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/LiquidCats/libraries/logger"
	"github.com/moby/moby/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LiquidCats/hive/internal/modules/auth"
	"github.com/LiquidCats/hive/internal/modules/gateway"
	"github.com/LiquidCats/hive/internal/modules/reconciler"
)

type hive struct {
	url string
	// logs has everything the three processes wrote.
	logs *syncBuffer
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// start runs a new Hive with empty databases. Tests cannot run in parallel: the processes read the environment.
func start(t *testing.T) *hive {
	t.Helper()

	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	public, _ := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	authPort, reconcilerPort, gatewayPort := freePort(t), freePort(t), freePort(t)

	for name, value := range map[string]string{
		"AUTH_RP_DISPLAY_NAME":           "Hive",
		"AUTH_RP_ID":                     rpID,
		"AUTH_RP_ORIGINS":                origin,
		"AUTH_SESSION_TTL":               "1h",
		"AUTH_IDENTITY_PRIVATE_KEY":      base64.StdEncoding.EncodeToString(seed),
		"AUTH_GRPC_PORT":                 authPort,
		"RECONCILER_GRPC_PORT":           reconcilerPort,
		"REPOSITORIES_ENCRYPTION_KEY":    base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)),
		"RECONCILER_IDENTITY_PUBLIC_KEY": base64.StdEncoding.EncodeToString(public),
		"DOCKER_HOST":                    "tcp://" + dockerEngine(t),
		"GATEWAY_HTTP_PORT":              gatewayPort,
		"GATEWAY_AUTH_ADDR":              "127.0.0.1:" + authPort,
		"GATEWAY_RECONCILER_ADDR":        "127.0.0.1:" + reconcilerPort,
		"GATEWAY_TRUSTED_ORIGINS":        origin,
	} {
		t.Setenv(name, value)
	}

	h := &hive{url: "http://127.0.0.1:" + gatewayPort, logs: &syncBuffer{}}
	log := logger.NewSlogAdapter(h.logs)
	authDB, reconcilerDB := memoryDB(t), memoryDB(t)

	ctx, cancel := context.WithCancel(context.Background())

	var processes sync.WaitGroup

	t.Cleanup(func() {
		cancel()
		processes.Wait()

		if t.Failed() {
			t.Log(h.logs.String())
		}
	})

	auth.Migrate(ctx, log, authDB)
	reconciler.Migrate(ctx, log, reconcilerDB)
	processes.Go(func() { auth.Run(ctx, log, authDB) })
	processes.Go(func() { reconciler.Run(ctx, log, reconcilerDB) })
	waitForPort(t, authPort)
	waitForPort(t, reconcilerPort)
	processes.Go(func() { gateway.Run(ctx, log) })
	waitForPort(t, gatewayPort)

	return h
}

func memoryDB(t *testing.T) *sql.DB {
	t.Helper()

	// :memory: is per connection; Connect defaults to a single one.
	db, err := sqlite.Connect(t.Context(), sqlite.WithDatabase(":memory:"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	return db
}

func freePort(t *testing.T) string {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	defer lis.Close()

	_, port, err := net.SplitHostPort(lis.Addr().String())
	require.NoError(t, err)

	return port
}

func waitForPort(t *testing.T, port string) {
	t.Helper()

	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = conn.Close()
		}

		return err == nil
	}, 10*time.Second, 20*time.Millisecond, "port %s", port)
}

// dockerEngine is a swarm manager with one node.
func dockerEngine(t *testing.T) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Api-Version", "1.47")

		if strings.HasSuffix(r.URL.Path, "/nodes") {
			node := swarm.Node{ID: "n1", Spec: swarm.NodeSpec{Role: swarm.NodeRoleManager}}
			node.Description.Hostname = "home"
			node.Description.Resources.NanoCPUs = 4_000_000_000
			node.Description.Resources.MemoryBytes = 8 << 30
			_ = json.NewEncoder(w).Encode([]swarm.Node{node})
		}
	}))
	t.Cleanup(srv.Close)

	return srv.Listener.Addr().String()
}

// response is an HTTP response with its body read.
type response struct {
	*http.Response

	body string
}

// field returns a top-level string field of the JSON body.
func (r response) field(t *testing.T, name string) string {
	t.Helper()

	var fields map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.body), &fields), r.body)

	value, _ := fields[name].(string)

	return value
}

func (r response) session() string {
	for _, c := range r.Cookies() {
		if c.Name == "session" {
			return c.Value
		}
	}

	return ""
}

// do sends the request with the session cookie, if set. A string body is sent raw.
func (h *hive) do(t *testing.T, method, path, session string, body any, headers ...string) response {
	t.Helper()

	var raw []byte

	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		var err error
		raw, err = json.Marshal(b)
		require.NoError(t, err)
	}

	for {
		req, err := http.NewRequestWithContext(t.Context(), method, h.url+path, bytes.NewReader(raw))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")

		for i := 0; i < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}

		if session != "" {
			req.AddCookie(&http.Cookie{Name: "session", Value: session})
		}

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)

		text, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())

		if resp.StatusCode == http.StatusTooManyRequests {
			time.Sleep(100 * time.Millisecond) // the gateway allows 10 requests per second

			continue
		}

		if session != "" {
			assert.NotContains(t, string(text), session, "a body never contains the session value")
		}

		return response{Response: resp, body: string(text)}
	}
}

// signUp registers a user with a passkey that verifies the user.
func (h *hive) signUp(t *testing.T, username string) (*authenticator, response) {
	t.Helper()

	key, challenge := h.startSignUp(t, username)
	resp := h.do(t, http.MethodPost, "/api/webauthn/register/finish", "", key.attest(t, challenge, flagUP|flagUV|flagAT))
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)

	return key, resp
}

func (h *hive) startSignUp(t *testing.T, username string) (*authenticator, string) {
	t.Helper()

	resp := h.do(t, http.MethodPost, "/api/webauthn/register/start", "", map[string]string{"username": username})
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)

	var options struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			User      struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.body), &options))

	userID, err := b64.DecodeString(options.PublicKey.User.ID)
	require.NoError(t, err)

	return newAuthenticator(userID), options.PublicKey.Challenge
}

func (h *hive) startSignIn(t *testing.T) string {
	t.Helper()

	// The web app sends no body.
	resp := h.do(t, http.MethodPost, "/api/webauthn/login/start", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, resp.body)

	var options struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.body), &options))

	return options.PublicKey.Challenge
}

func (h *hive) signIn(t *testing.T, key *authenticator) response {
	t.Helper()

	return h.do(t, http.MethodPost, "/api/webauthn/login/finish", "", key.assert(t, h.startSignIn(t), flagUP|flagUV))
}

// assertError checks the status and the {code, message} body.
func assertError(t *testing.T, resp response, status int, code string) {
	t.Helper()

	assert.Equal(t, status, resp.StatusCode, resp.body)
	assert.Equal(t, code, resp.field(t, "code"))
	assert.NotEmpty(t, resp.field(t, "message"))
}
