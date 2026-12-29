package app

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"

	"github.com/rotisserie/eris"

	"github.com/LiquidCats/hive/internal/kernel/values"
)

const (
	// keySize is the AES-256 key length.
	keySize = 32

	passwordColumn      = "password"
	sshPrivateKeyColumn = "ssh_private_key"
)

// NewCipher returns the AES-256-GCM cipher for [NewRepos] from a 32-byte key.
// ponytail: single key, no rotation; prefix sealed values with a key ID when rotation is needed.
func NewCipher(key []byte) (cipher.AEAD, error) {
	if len(key) != keySize {
		return nil, eris.New("encryption key must be 32 bytes")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, eris.Wrap(err, "new aes cipher")
	}

	aead, err := cipher.NewGCMWithRandomNonce(block)

	return aead, eris.Wrap(err, "new gcm")
}

// seal encrypts a secret bound to its row and column, so ciphertext moved elsewhere fails to open; "" stays "".
func (r *Repos) seal(id values.RepoID, column, secret string) string {
	if secret == "" {
		return ""
	}

	//nolint:gosec // the nonce must be nil: the cipher makes a random one
	return base64.StdEncoding.EncodeToString(r.aead.Seal(nil, nil, []byte(secret), sealedData(id, column)))
}

func (r *Repos) open(id values.RepoID, column, sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}

	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", eris.Wrapf(err, "decode %s", column)
	}

	secret, err := r.aead.Open(nil, nil, raw, sealedData(id, column))
	if err != nil {
		return "", eris.Wrapf(err, "open %s", column)
	}

	return string(secret), nil
}

// sealedData is the associated data: id || column.
func sealedData(id values.RepoID, column string) []byte {
	return append(id[:], column...)
}
