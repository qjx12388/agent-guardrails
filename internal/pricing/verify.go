package pricing

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// SignatureDomainPrefix domain-separates pricing.yaml signatures to prevent cross-context replay.
const SignatureDomainPrefix = "aguard-pricing-v1\n"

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

// DomainSeparatedMessage prepends the domain-separation prefix to raw pricing.yaml bytes.
func DomainSeparatedMessage(payload []byte) []byte {
	msg := make([]byte, 0, len(SignatureDomainPrefix)+len(payload))
	msg = append(msg, SignatureDomainPrefix...)
	msg = append(msg, payload...)
	return msg
}

// SignPayload signs canonical pricing.yaml bytes with domain separation and returns the detached envelope.
func SignPayload(keyID string, priv ed25519.PrivateKey, payload []byte) []byte {
	sig := ed25519.Sign(priv, DomainSeparatedMessage(payload))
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

// VerifySignature verifies detached Ed25519 signature sigBytes against payload using keyring.
// Returns matched keyID and hex SHA-256 of payload on success.
func VerifySignature(payload, sigBytes []byte, keyring map[string]ed25519.PublicKey) (string, string, error) {
	env, err := ParseDetachedSignature(sigBytes)
	if err != nil {
		return "", "", err
	}
	pub, ok := keyring[env.KeyID]
	if !ok || len(pub) != ed25519.PublicKeySize {
		return "", "", fmt.Errorf("unknown pricing signing key_id %q", env.KeyID)
	}
	sig, err := base64.StdEncoding.DecodeString(env.Sig)
	if err != nil {
		return "", "", fmt.Errorf("decode base64 signature: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return "", "", fmt.Errorf("invalid ed25519 signature size %d (want %d)", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, DomainSeparatedMessage(payload), sig) {
		return "", "", fmt.Errorf("ed25519 signature verification failed for key_id %q", env.KeyID)
	}
	return env.KeyID, SHA256Hex(payload), nil
}
