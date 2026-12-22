//go:build ignore

// Release helper for generating Ed25519 signing keys and signing pricing.yaml feeds offline.
// Usage:
//
//	go run scripts/sign-pricing.go -keygen -key-id aguard-pricing-2026-01 -out-priv /secure/path/priv.key
//	go run scripts/sign-pricing.go -key /secure/path/priv.key -key-id aguard-pricing-2026-01 -in internal/pricing/pricing.yaml -out pricing.yaml.sig
//	go run scripts/sign-pricing.go -verify -pub <key_id:base64> -in internal/pricing/pricing.yaml -sig pricing.yaml.sig
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

func main() {
	keygen := flag.Bool("keygen", false, "generate a fresh Ed25519 keypair (never commit private key!)")
	verify := flag.Bool("verify", false, "verify a detached signature against pricing.yaml")
	keyID := flag.String("key-id", "aguard-pricing-2026-01", "signing key identifier")
	outPriv := flag.String("out-priv", "", "output path for base64 private key (0600)")
	privPath := flag.String("key", "", "path to base64 Ed25519 private key file")
	pubSpec := flag.String("pub", "", "public key override <key_id>:<base64> for -verify")
	inPath := flag.String("in", "", "input pricing.yaml path")
	outPath := flag.String("out", "", "output pricing.yaml.sig path")
	sigPath := flag.String("sig", "", "detached signature path for -verify")
	flag.Parse()

	switch {
	case *keygen:
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fatal(err)
		}
		if *outPriv != "" {
			if err := os.WriteFile(*outPriv, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
				fatal(err)
			}
			fmt.Fprintf(os.Stderr, "wrote private key (0600) to %s (DO NOT COMMIT)\n", *outPriv)
		} else {
			fmt.Printf("PRIVATE_KEY_BASE64=%s\n", base64.StdEncoding.EncodeToString(priv))
		}
		fmt.Printf("PUBLIC_KEY_SPEC=%s:%s\n", *keyID, base64.StdEncoding.EncodeToString(pub))
	case *verify:
		if *inPath == "" || *sigPath == "" {
			fatal(fmt.Errorf("-verify requires -in and -sig"))
		}
		data, err := os.ReadFile(*inPath)
		if err != nil {
			fatal(err)
		}
		sigBytes, err := os.ReadFile(*sigPath)
		if err != nil {
			fatal(err)
		}
		ring := pricing.DefaultKeyRing()
		if *pubSpec != "" {
			id, pub, err := pricing.ParsePublicKeyOverride(*pubSpec)
			if err != nil {
				fatal(err)
			}
			ring = map[string]ed25519.PublicKey{id: pub}
		}
		matchedID, sha, err := pricing.VerifySignature(data, sigBytes, ring)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("OK key_id=%s sha256=%s\n", matchedID, sha)
	default:
		if *privPath == "" || *inPath == "" || *outPath == "" {
			fatal(fmt.Errorf("signing requires -key, -in, and -out (or use -keygen / -verify)"))
		}
		privRaw, err := os.ReadFile(*privPath)
		if err != nil {
			fatal(err)
		}
		privBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(privRaw)))
		if err != nil || len(privBytes) != ed25519.PrivateKeySize {
			fatal(fmt.Errorf("invalid base64 ed25519 private key in %s", *privPath))
		}
		data, err := os.ReadFile(*inPath)
		if err != nil {
			fatal(err)
		}
		sig := pricing.SignPayload(*keyID, ed25519.PrivateKey(privBytes), data)
		if err := os.WriteFile(*outPath, sig, 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("signed %s -> %s (key_id=%s sha256=%s)\n", *inPath, *outPath, *keyID, pricing.SHA256Hex(data))
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "sign-pricing: %v\n", err)
	os.Exit(1)
}
