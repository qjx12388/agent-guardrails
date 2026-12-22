package policy

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/signing"
)

const maxBundleSigBytes = 16 * 1024

// SignBundle signs bundle YAML bytes with domain separation ("aguard-policy-v1\n").
func SignBundle(keyID string, priv ed25519.PrivateKey, payload []byte) []byte {
	return signing.SignPayload(signing.DomainPolicy, keyID, priv, payload)
}

// VerifyBundleBytes verifies a detached Ed25519 signature for policy bundle bytes.
func VerifyBundleBytes(payload, sigBytes []byte, pubKeyOverride string) (keyID, shaHex string, err error) {
	ring := pricing.DefaultKeyRing()
	if strings.TrimSpace(pubKeyOverride) != "" {
		id, pub, perr := signing.ParsePublicKeyOverride(pubKeyOverride)
		if perr != nil {
			return "", "", perr
		}
		ring = map[string]ed25519.PublicKey{id: pub}
	}
	keyID, shaHex, err = signing.VerifySignature(signing.DomainPolicy, payload, sigBytes, ring)
	if err != nil {
		return "", "", fmt.Errorf("policy signature verification failed: %w", err)
	}
	return keyID, shaHex, nil
}

// VerifyBundleFile reads bundlePath and its detached sig (<bundle>.sig or sigFile) and verifies it.
func VerifyBundleFile(bundlePath, sigFile, pubKeyOverride string) ([]byte, string, string, error) {
	data, err := os.ReadFile(bundlePath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read policy bundle %s: %w", bundlePath, err)
	}
	if len(data) > MaxBundleBytes {
		return nil, "", "", fmt.Errorf("policy bundle exceeds %d byte limit", MaxBundleBytes)
	}
	sp := strings.TrimSpace(sigFile)
	if sp == "" {
		sp = bundlePath + ".sig"
	}
	sigBytes, err := os.ReadFile(sp)
	if err != nil {
		return nil, "", "", fmt.Errorf("read policy signature %s: %w", sp, err)
	}
	if len(sigBytes) > maxBundleSigBytes {
		return nil, "", "", fmt.Errorf("policy signature exceeds %d byte limit", maxBundleSigBytes)
	}
	keyID, shaHex, err := VerifyBundleBytes(data, sigBytes, pubKeyOverride)
	if err != nil {
		return nil, "", "", err
	}
	return data, keyID, shaHex, nil
}
