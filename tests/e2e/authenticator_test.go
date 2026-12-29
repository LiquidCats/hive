package e2e_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"
	"uuid"

	"github.com/fxamacker/cbor/v2"
)

const (
	rpID   = "hive.test"
	origin = "https://hive.test"
)

var b64 = base64.RawURLEncoding

// authenticator is a software passkey: "none" attestation, ES256 key.
type authenticator struct {
	id      []byte
	userID  []byte
	key     *ecdsa.PrivateKey
	counter uint32
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
)

func newAuthenticator(userID []byte) *authenticator {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	_, _ = rand.Read(id)

	return &authenticator{id: id, userID: userID, key: key}
}

func (a *authenticator) user() string { return uuid.UUID(a.userID).String() }

func (a *authenticator) authData(flags byte) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	data := append(rpHash[:], flags)

	return binary.BigEndian.AppendUint32(data, a.counter)
}

func clientData(t *testing.T, typ, challenge string) []byte {
	t.Helper()

	data, err := json.Marshal(map[string]string{"type": typ, "challenge": challenge, "origin": origin})
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func (a *authenticator) attest(t *testing.T, challenge string, flags byte) map[string]any {
	t.Helper()

	point, err := a.key.PublicKey.Bytes() // 0x04 || X || Y
	if err != nil {
		t.Fatal(err)
	}

	cose, err := cbor.Marshal(map[int]any{
		1:  2,  // kty: EC2
		3:  -7, // alg: ES256
		-1: 1,  // crv: P-256
		-2: point[1:33],
		-3: point[33:],
	})
	if err != nil {
		t.Fatal(err)
	}

	data := a.authData(flags)
	data = append(data, make([]byte, 16)...) // AAGUID
	data = binary.BigEndian.AppendUint16(data, uint16(len(a.id)))
	data = append(data, a.id...)
	data = append(data, cose...)

	attestation, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})
	if err != nil {
		t.Fatal(err)
	}

	return map[string]any{
		"id":    b64.EncodeToString(a.id),
		"rawId": b64.EncodeToString(a.id),
		"type":  "public-key",
		"response": map[string]string{
			"clientDataJSON":    b64.EncodeToString(clientData(t, "webauthn.create", challenge)),
			"attestationObject": b64.EncodeToString(attestation),
		},
	}
}

func (a *authenticator) assert(t *testing.T, challenge string, flags byte) map[string]any {
	t.Helper()

	a.counter++
	data := a.authData(flags)
	client := clientData(t, "webauthn.get", challenge)
	clientHash := sha256.Sum256(client)
	digest := sha256.Sum256(append(bytes.Clone(data), clientHash[:]...))

	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}

	return map[string]any{
		"id":    b64.EncodeToString(a.id),
		"rawId": b64.EncodeToString(a.id),
		"type":  "public-key",
		"response": map[string]string{
			"clientDataJSON":    b64.EncodeToString(client),
			"authenticatorData": b64.EncodeToString(data),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(a.userID),
		},
	}
}
