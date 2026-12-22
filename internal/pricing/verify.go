package pricing

import (
	"crypto/ed25519"
	"fmt"

	"github.com/agent-guardrails/aguard/internal/signing"
)

// SignatureDomainPrefix domain-separates pricing.yaml signatures to prevent cross-context replay.
const SignatureDomainPrefix = signing.DomainPricing

// DetachedSig represents a detached Ed25519 signature envelope.
type DetachedSig = signing.DetachedSig

// SHA256Hex computes lowercase hex SHA-256 of payload.
func SHA256Hex(payload []byte) string {
	return signing.SHA256Hex(payload)
}

// DomainSeparatedMessage prepends the domain-separation prefix to raw pricing.yaml bytes.
func DomainSeparatedMessage(payload []byte) []byte {
	return signing.DomainSeparatedMessage(SignatureDomainPrefix, payload)
}

// SignPayload signs canonical pricing.yaml bytes with domain separation and returns the detached envelope.
func SignPayload(keyID string, priv ed25519.PrivateKey, payload []byte) []byte {
	return signing.SignPayload(SignatureDomainPrefix, keyID, priv, payload)
}

// FormatDetachedSignature renders a detached signature in canonical key=value format.
func FormatDetachedSignature(keyID string, sig []byte) []byte {
	return signing.FormatDetachedSignature(keyID, sig)
}

// ParseDetachedSignature parses either JSON ({"key_id":"...","sig":"..."}) or key_id=... / sig=... lines.
func ParseDetachedSignature(data []byte) (DetachedSig, error) {
	return signing.ParseDetachedSignature(data)
}

// VerifySignature verifies detached Ed25519 signature sigBytes against payload using keyring.
// Returns matched keyID and hex SHA-256 of payload on success.
func VerifySignature(payload, sigBytes []byte, keyring map[string]ed25519.PublicKey) (string, string, error) {
	keyID, sha, err := signing.VerifySignature(SignatureDomainPrefix, payload, sigBytes, keyring)
	if err != nil {
		return "", "", fmt.Errorf("pricing: %w", err)
	}
	return keyID, sha, nil
}
