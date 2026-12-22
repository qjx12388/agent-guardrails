package signing

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// DomainPricing domain-separates pricing.yaml Ed25519 signatures.
	DomainPricing = "aguard-pricing-v1\n"
	// DomainPolicy domain-separates .aguard-bundle.yaml Ed25519 signatures.
	DomainPolicy = "aguard-policy-v1\n"
)

// DetachedSig represents a detached Ed25519 signature envelope.
type DetachedSig struct {
	KeyID string `json:"key_id"`
	Sig   string `json:"sig"`
}

// SHA256Hex computes lowercase hex SHA-256 of payload.
func SHA256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// DomainSeparatedMessage prepends domain to payload to prevent cross-context replay.
func DomainSeparatedMessage(domain string, payload []byte) []byte {
	msg := make([]byte, 0, len(domain)+len(payload))
	msg = append(msg, domain...)
	msg = append(msg, payload...)
	return msg
}

// SignPayload signs payload under domain and renders a detached signature envelope.
func SignPayload(domain, keyID string, priv ed25519.PrivateKey, payload []byte) []byte {
	sig := ed25519.Sign(priv, DomainSeparatedMessage(domain, payload))
	return FormatDetachedSignature(keyID, sig)
}

// FormatDetachedSignature renders a detached signature in canonical key=value format.
func FormatDetachedSignature(keyID string, sig []byte) []byte {
	return []byte(fmt.Sprintf("key_id=%s\nsig=%s\n", strings.TrimSpace(keyID), base64.StdEncoding.EncodeToString(sig)))
}

// ParseDetachedSignature parses either JSON ({"key_id":"...","sig":"..."}) or key_id=... / sig=... lines.
func ParseDetachedSignature(data []byte) (DetachedSig, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return DetachedSig{}, fmt.Errorf("empty signature file")
	}
	var env DetachedSig
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
			return DetachedSig{}, fmt.Errorf("parse JSON signature: %w", err)
		}
	} else {
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				return DetachedSig{}, fmt.Errorf("invalid signature line %q", line)
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "key_id":
				env.KeyID = strings.TrimSpace(v)
			case "sig":
				env.Sig = strings.TrimSpace(v)
			}
		}
	}
	if env.KeyID == "" {
		return DetachedSig{}, fmt.Errorf("signature missing key_id")
	}
	if env.Sig == "" {
		return DetachedSig{}, fmt.Errorf("signature missing sig")
	}
	return env, nil
}

// VerifySignature verifies detached Ed25519 signature sigBytes against payload under domain using keyring.
// Returns matched keyID and hex SHA-256 of payload on success.
func VerifySignature(domain string, payload, sigBytes []byte, keyring map[string]ed25519.PublicKey) (string, string, error) {
	env, err := ParseDetachedSignature(sigBytes)
	if err != nil {
		return "", "", err
	}
	pub, ok := keyring[env.KeyID]
	if !ok || len(pub) != ed25519.PublicKeySize {
		return "", "", fmt.Errorf("unknown signing key_id %q", env.KeyID)
	}
	sig, err := base64.StdEncoding.DecodeString(env.Sig)
	if err != nil {
		return "", "", fmt.Errorf("decode base64 signature: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return "", "", fmt.Errorf("invalid ed25519 signature size %d (want %d)", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, DomainSeparatedMessage(domain, payload), sig) {
		return "", "", fmt.Errorf("ed25519 signature verification failed for key_id %q", env.KeyID)
	}
	return env.KeyID, SHA256Hex(payload), nil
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
