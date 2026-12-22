package pricing

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEd25519VerifyAndUpdate(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "test-key-1"
	pubSpec := fmt.Sprintf("%s:%s", keyID, base64.StdEncoding.EncodeToString(pub))
	payload := []byte(validPricingFixture)
	sig := SignPayload(keyID, priv, payload)

	dir := t.TempDir()
	src := filepath.Join(dir, "pricing.yaml")
	sigFile := src + ".sig"
	dest := filepath.Join(dir, "installed.yaml")
	sentinel := []byte("version: keep-me\nmodels:\n  m:\n    provider: openai\n    input_per_1m: \"1\"\n    output_per_1m: \"1\"\n")
	if err := os.WriteFile(dest, sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sigFile, sig, 0o600); err != nil {
		t.Fatal(err)
	}

	// Valid key=value detached signature installs cleanly.
	meta, err := UpdateFromFileVerified(src, dest, UpdateOptions{VerifySig: true, PubKeyOverride: pubSpec})
	if err != nil {
		t.Fatalf("UpdateFromFileVerified failed: %v", err)
	}
	if !meta.SigVerified || meta.KeyID != keyID || meta.SHA256 != SHA256Hex(payload) {
		t.Fatalf("unexpected meta: verified=%v key_id=%q sha=%q", meta.SigVerified, meta.KeyID, meta.SHA256)
	}

	// JSON detached signature format also accepted.
	jsonSig := fmt.Sprintf(`{"key_id":%q,"sig":%q}`, keyID, base64.StdEncoding.EncodeToString(ed25519.Sign(priv, DomainSeparatedMessage(payload))))
	jsonSigFile := filepath.Join(dir, "pricing.json.sig")
	_ = os.WriteFile(jsonSigFile, []byte(jsonSig), 0o600)
	if _, err := UpdateFromFileVerified(src, dest, UpdateOptions{VerifySig: true, SigFile: jsonSigFile, PubKeyOverride: pubSpec}); err != nil {
		t.Fatalf("JSON sig envelope failed: %v", err)
	}

	// Reset dest to sentinel and verify all failure modes leave dest untouched.
	_ = os.WriteFile(dest, sentinel, 0o600)

	// 1. Flipped 1 byte in YAML.
	tampered := append([]byte(nil), payload...)
	tampered[len(tampered)-2] ^= 0x01
	tamperedSrc := filepath.Join(dir, "tampered.yaml")
	_ = os.WriteFile(tamperedSrc, tampered, 0o600)
	_ = os.WriteFile(tamperedSrc+".sig", sig, 0o600)
	if _, err := UpdateFromFileVerified(tamperedSrc, dest, UpdateOptions{VerifySig: true, PubKeyOverride: pubSpec}); err == nil {
		t.Fatal("expected tampered YAML to fail signature check")
	}

	// 2. Unknown key_id.
	wrongKeySig := SignPayload("unknown-key", priv, payload)
	wrongSigFile := filepath.Join(dir, "wrong.sig")
	_ = os.WriteFile(wrongSigFile, wrongKeySig, 0o600)
	if _, err := UpdateFromFileVerified(src, dest, UpdateOptions{VerifySig: true, SigFile: wrongSigFile, PubKeyOverride: pubSpec}); err == nil {
		t.Fatal("expected unknown key_id to fail")
	}

	// 3. Missing signature file.
	noSigSrc := filepath.Join(dir, "nosig.yaml")
	_ = os.WriteFile(noSigSrc, payload, 0o600)
	if _, err := UpdateFromFileVerified(noSigSrc, dest, UpdateOptions{VerifySig: true, PubKeyOverride: pubSpec}); err == nil {
		t.Fatal("expected missing .sig to fail")
	}

	// 4. Domain separation check (raw unsigned-prefix signature must fail).
	rawSig := FormatDetachedSignature(keyID, ed25519.Sign(priv, payload))
	rawSigFile := filepath.Join(dir, "raw.sig")
	_ = os.WriteFile(rawSigFile, rawSig, 0o600)
	if _, err := UpdateFromFileVerified(src, dest, UpdateOptions{VerifySig: true, SigFile: rawSigFile, PubKeyOverride: pubSpec}); err == nil {
		t.Fatal("expected non-domain-separated signature to fail")
	}

	got, _ := os.ReadFile(dest)
	if string(got) != string(sentinel) {
		t.Fatal("existing pricing.yaml was modified after failed signature verification!")
	}

	// HTTPS remote verified fetch + HTTPS->HTTP sig redirect refusal.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pricing.yaml":
			_, _ = w.Write(payload)
		case "/pricing.yaml.sig":
			_, _ = w.Write(sig)
		case "/bad.sig":
			http.Redirect(w, r, "http://example.com/pricing.yaml.sig", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	umeta, err := UpdateFromURLVerified(context.Background(), srv.URL+"/pricing.yaml", dest, UpdateOptions{
		VerifySig:      true,
		PubKeyOverride: pubSpec,
		Client:         srv.Client(),
	})
	if err != nil {
		t.Fatalf("UpdateFromURLVerified failed: %v", err)
	}
	if !umeta.SigVerified || umeta.KeyID != keyID {
		t.Fatalf("unexpected url meta: %+v", umeta)
	}

	_ = os.WriteFile(dest, sentinel, 0o600)
	if _, err := UpdateFromURLVerified(context.Background(), srv.URL+"/pricing.yaml", dest, UpdateOptions{
		VerifySig:      true,
		SigURL:         srv.URL + "/bad.sig",
		PubKeyOverride: pubSpec,
		Client:         srv.Client(),
	}); err == nil {
		t.Fatal("expected HTTPS->HTTP redirect on .sig URL to fail")
	}
	got, _ = os.ReadFile(dest)
	if string(got) != string(sentinel) {
		t.Fatal("existing pricing.yaml overwritten after failed sig redirect")
	}
}
