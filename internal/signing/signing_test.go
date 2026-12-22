package signing

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"testing"
)

func TestDomainSeparationPreventsCrossContextReplay(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "test-domain-key"
	ring := map[string]ed25519.PublicKey{keyID: pub}
	payload := []byte("version: 1\n")

	pricingSig := SignPayload(DomainPricing, keyID, priv, payload)
	policySig := SignPayload(DomainPolicy, keyID, priv, payload)

	if id, sha, err := VerifySignature(DomainPricing, payload, pricingSig, ring); err != nil || id != keyID || sha != SHA256Hex(payload) {
		t.Fatalf("pricing sig verify failed: id=%q sha=%q err=%v", id, sha, err)
	}
	if _, _, err := VerifySignature(DomainPolicy, payload, pricingSig, ring); err == nil {
		t.Fatal("expected pricing signature to be rejected under policy domain")
	}
	if id, _, err := VerifySignature(DomainPolicy, payload, policySig, ring); err != nil || id != keyID {
		t.Fatalf("policy sig verify failed: id=%q err=%v", id, err)
	}
	if _, _, err := VerifySignature(DomainPricing, payload, policySig, ring); err == nil {
		t.Fatal("expected policy signature to be rejected under pricing domain")
	}

	spec := fmt.Sprintf("%s:%s", keyID, base64.StdEncoding.EncodeToString(pub))
	gotID, gotPub, err := ParsePublicKeyOverride(spec)
	if err != nil || gotID != keyID || string(gotPub) != string(pub) {
		t.Fatalf("ParsePublicKeyOverride failed: id=%q err=%v", gotID, err)
	}
}
