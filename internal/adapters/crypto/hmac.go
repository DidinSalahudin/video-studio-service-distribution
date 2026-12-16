package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
)

// SignHMACSHA256 generates a lowercase hex-encoded HMAC-SHA256 signature.
func SignHMACSHA256(payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyHMACSHA256 verifies the payload using constant-time comparison.
func VerifyHMACSHA256(payload []byte, secret, expectedHex string) bool {
	sig := SignHMACSHA256(payload, secret)
	return subtle.ConstantTimeCompare([]byte(sig), []byte(expectedHex)) == 1
}
