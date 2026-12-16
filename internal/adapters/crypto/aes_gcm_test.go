package crypto_test

import (
	"crypto/rand"
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAESGCM_RoundTrip(t *testing.T) {
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(t, err)

	originalText := "ya_29.a0AXooCg-sensitive-oauth-access-token-12345"

	ciphertext, err := crypto.EncryptAESGCM(originalText, key)
	require.NoError(t, err)
	assert.NotEmpty(t, ciphertext)
	assert.NotEqual(t, originalText, string(ciphertext))

	decrypted, err := crypto.DecryptAESGCM(ciphertext, key)
	require.NoError(t, err)
	assert.Equal(t, originalText, decrypted)
}

func TestAESGCM_InvalidKeySize(t *testing.T) {
	shortKey := []byte("short-key")
	_, err := crypto.EncryptAESGCM("hello", shortKey)
	assert.ErrorIs(t, err, crypto.ErrInvalidKeySize)

	_, err = crypto.DecryptAESGCM([]byte("hello"), shortKey)
	assert.ErrorIs(t, err, crypto.ErrInvalidKeySize)
}

func TestAESGCM_TamperedCiphertext(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)

	ciphertext, err := crypto.EncryptAESGCM("secret", key)
	require.NoError(t, err)

	// Tamper ciphertext
	ciphertext[len(ciphertext)-1] ^= 0xFF

	_, err = crypto.DecryptAESGCM(ciphertext, key)
	assert.ErrorIs(t, err, crypto.ErrDecryptionFailed)
}

func TestHMACSHA256(t *testing.T) {
	secret := "test-secret-key"
	payload := []byte(`{"event":"publish.completed"}`)

	sig := crypto.SignHMACSHA256(payload, secret)
	assert.NotEmpty(t, sig)

	assert.True(t, crypto.VerifyHMACSHA256(payload, secret, sig))
	assert.False(t, crypto.VerifyHMACSHA256(payload, "wrong-secret", sig))
	assert.False(t, crypto.VerifyHMACSHA256([]byte(`{"tampered":true}`), secret, sig))
}
