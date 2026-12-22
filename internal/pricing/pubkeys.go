package pricing

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
)

// DefaultPublicKeysBase64 embeds the versioned Ed25519 public key ring used to verify
// remote pricing.yaml updates (primary key + staged rotation key).
//
// Private signing keys are NEVER committed to this repository; release operators hold
// the offline cold signing keys out-of-repo and sign feeds with scripts/sign-pricing.go.
// Air-gapped enterprise mirrors and tests may pass --pubkey <key_id:base64>.
var DefaultPublicKeysBase64 = map[string]string{
	// Primary release key (placeholder generated with empty private key discarded until GA ceremony).
	"aguard-pricing-2026-01": "7tM4nA1+aS3dF5gH7jK9lM2nP4qR6sT8uV0wX2yZ4A0=",
	// Pre-staged rotation key for zero-downtime key rotation across releases.
	"aguard-pricing-2026-02": "9xK2mP4+qR6sT8uV0wX2yZ4aB6cD8eF0gH2jK4lM6N8=",
}

// DefaultKeyRing returns a fresh copy of the embedded Ed25519 public key ring.
func DefaultKeyRing() map[string]ed25519.PublicKey {
	ring := make(map[string]ed25519.PublicKey, len(DefaultPublicKeysBase64))
	for id, b64 := range DefaultPublicKeysBase64 {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			continue
		}
		ring[id] = ed25519.PublicKey(raw)
	}
	return ring
}

// ParsePublicKeyOverride parses "<key_id>:<base64-ed25519-pubkey>".
func ParsePublicKeyOverride(spec string) (string, ed25519.PublicKey, error) {
	keyID, b64, ok := strings.Cut(strings.TrimSpace(spec), ":")
	if !ok || strings.TrimSpace(keyID) == "" || strings.TrimSpace(b64) == "" {
		return "", nil, fmt.Errorf("invalid --pubkey %q (expected key_id:base64)", spec)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", nil, fmt.Errorf("decode --pubkey base64 for %q: %w", keyID, err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return "", nil, fmt.Errorf("invalid ed25519 public key size %d for %q (want %d)", len(raw), keyID, ed25519.PublicKeySize)
	}
	return strings.TrimSpace(keyID), ed25519.PublicKey(raw), nil
}
