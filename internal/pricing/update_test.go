package pricing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const validPricingFixture = `schema_version: "1"
version: "2026-12-22"
effective_date: "2026-12-22"
currency: "USD"
models:
  gpt-4o:
    provider: openai
    input_per_1m: "2.00"
    output_per_1m: "8.00"
`

func TestUpdateFromFileAtomicAndRejectInvalid(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pricing.yaml")
	src := filepath.Join(dir, "new.yaml")
	if err := os.WriteFile(src, []byte(validPricingFixture), 0o600); err != nil {
		t.Fatal(err)
	}

	tbl, _, err := UpdateFromFile(src, dest)
	if err != nil {
		t.Fatalf("UpdateFromFile failed: %v", err)
	}
	if tbl.Version != "2026-12-22" {
		t.Fatalf("version = %q, want 2026-12-22", tbl.Version)
	}
	fi, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("stat dest: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("dest perms = %v, want 0600", fi.Mode().Perm())
	}

	// Corrupt source must fail without overwriting existing valid pricing.yaml.
	bad := filepath.Join(dir, "bad.yaml")
	_ = os.WriteFile(bad, []byte("version: broken\nmodels: {}\n"), 0o600)
	if _, _, err := UpdateFromFile(bad, dest); err == nil {
		t.Fatal("expected error on invalid pricing yaml")
	}
	got, _ := os.ReadFile(dest)
	if string(got) != validPricingFixture {
		t.Fatal("existing pricing.yaml was overwritten by invalid update")
	}
}

func TestUpdateFromURLHTTPSEnforcement(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "pricing.yaml")

	if _, err := ValidateHTTPSURL("http://example.com/pricing.yaml"); err == nil {
		t.Fatal("expected http:// URL to be rejected")
	}
	if _, err := ValidateHTTPSURL("file:///etc/passwd"); err == nil {
		t.Fatal("expected file:// URL to be rejected")
	}
	if _, _, err := UpdateFromURL(context.Background(), "http://example.com/pricing.yaml", dest, nil); err == nil {
		t.Fatal("expected UpdateFromURL to reject http://")
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte(validPricingFixture))
	}))
	defer srv.Close()

	tbl, _, err := UpdateFromURL(context.Background(), srv.URL+"/pricing.yaml", dest, srv.Client())
	if err != nil {
		t.Fatalf("UpdateFromURL TLS failed: %v", err)
	}
	if tbl.Version != "2026-12-22" {
		t.Fatalf("version = %q, want 2026-12-22", tbl.Version)
	}

	// Redirect from HTTPS to HTTP must be refused.
	redirSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/pricing.yaml", http.StatusFound)
	}))
	defer redirSrv.Close()
	if _, _, err := UpdateFromURL(context.Background(), redirSrv.URL+"/pricing.yaml", dest, redirSrv.Client()); err == nil {
		t.Fatal("expected HTTPS->HTTP redirect to be refused")
	}
}
