package pricing

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxPricingFileBytes = 2 * 1024 * 1024
const maxPricingSigBytes = 16 * 1024

// UpdateOptions configures optional Ed25519 signature verification during pricing updates.
type UpdateOptions struct {
	VerifySig      bool
	SigFile        string
	SigURL         string
	PubKeyOverride string // "<key_id>:<base64-ed25519-pubkey>"
	Client         *http.Client
}

// UpdateMeta returns metadata about an applied pricing table update.
type UpdateMeta struct {
	Table       *Table
	Data        []byte
	SigVerified bool
	KeyID       string
	SHA256      string
}

func resolveKeyRing(override string) (map[string]ed25519.PublicKey, error) {
	if strings.TrimSpace(override) == "" {
		return DefaultKeyRing(), nil
	}
	keyID, pub, err := ParsePublicKeyOverride(override)
	if err != nil {
		return nil, err
	}
	return map[string]ed25519.PublicKey{keyID: pub}, nil
}

// UpdateFromFile validates a local pricing YAML file and atomically installs it to destPath.
func UpdateFromFile(srcPath, destPath string) (*Table, []byte, error) {
	meta, err := UpdateFromFileVerified(srcPath, destPath, UpdateOptions{})
	if err != nil {
		return nil, nil, err
	}
	return meta.Table, meta.Data, nil
}

// UpdateFromFileVerified reads a local pricing YAML file, optionally verifies its detached Ed25519
// signature, parses it, and atomically installs it to destPath (aborting untouched on any failure).
func UpdateFromFileVerified(srcPath, destPath string, opts UpdateOptions) (*UpdateMeta, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, fmt.Errorf("read pricing file %s: %w", srcPath, err)
	}
	if len(data) > maxPricingFileBytes {
		return nil, fmt.Errorf("pricing file exceeds %d byte limit", maxPricingFileBytes)
	}

	var sigVerified bool
	var keyID string
	shaHex := SHA256Hex(data)
	needSig := opts.VerifySig || strings.TrimSpace(opts.SigFile) != ""
	if needSig {
		sigPath := strings.TrimSpace(opts.SigFile)
		if sigPath == "" {
			sigPath = srcPath + ".sig"
		}
		sigBytes, err := os.ReadFile(sigPath)
		if err != nil {
			return nil, fmt.Errorf("read pricing signature %s: %w", sigPath, err)
		}
		if len(sigBytes) > maxPricingSigBytes {
			return nil, fmt.Errorf("pricing signature exceeds %d byte limit", maxPricingSigBytes)
		}
		ring, err := resolveKeyRing(opts.PubKeyOverride)
		if err != nil {
			return nil, err
		}
		keyID, shaHex, err = VerifySignature(data, sigBytes, ring)
		if err != nil {
			return nil, fmt.Errorf("pricing signature verification failed: %w", err)
		}
		sigVerified = true
	}

	tbl, err := Parse(data, srcPath)
	if err != nil {
		return nil, err
	}
	if err := writeAtomicFile(destPath, data, 0o600); err != nil {
		return nil, err
	}
	return &UpdateMeta{
		Table:       tbl,
		Data:        data,
		SigVerified: sigVerified,
		KeyID:       keyID,
		SHA256:      shaHex,
	}, nil
}

// ValidateHTTPSURL enforces strictly opt-in HTTPS-only URLs for pricing refresh.
func ValidateHTTPSURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid pricing URL %q: %w", rawURL, err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("refusing non-HTTPS pricing URL %q (only https:// is permitted)", rawURL)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid pricing URL %q: missing host", rawURL)
	}
	return u, nil
}

// UpdateFromURL fetches a pricing YAML over HTTPS, validates it, and atomically installs it to destPath.
// Pass client == nil to use a bounded default HTTP client.
func UpdateFromURL(ctx context.Context, rawURL, destPath string, client *http.Client) (*Table, []byte, error) {
	meta, err := UpdateFromURLVerified(ctx, rawURL, destPath, UpdateOptions{Client: client})
	if err != nil {
		return nil, nil, err
	}
	return meta.Table, meta.Data, nil
}

func makeSafeHTTPSClient(client *http.Client) http.Client {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	safeClient := *client
	origCheck := client.CheckRedirect
	safeClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("pricing URL exceeded maximum redirects (10)")
		}
		if _, err := ValidateHTTPSURL(req.URL.String()); err != nil {
			return fmt.Errorf("redirect refused: %w", err)
		}
		if origCheck != nil {
			return origCheck(req, via)
		}
		return nil
	}
	return safeClient
}

func fetchHTTPSBytes(ctx context.Context, safeClient *http.Client, rawURL string, maxBytes int64, label string) ([]byte, error) {
	if _, err := ValidateHTTPSURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", label, err)
	}
	resp, err := safeClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s %s: %w", label, rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s %s returned HTTP %d", label, rawURL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s response: %w", label, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s response exceeds %d byte limit", label, maxBytes)
	}
	return data, nil
}

// UpdateFromURLVerified fetches a pricing YAML over HTTPS (enforcing CheckRedirect),
// optionally verifies its detached Ed25519 signature (--sig-url or <url>.sig / --sig-file),
// validates YAML, and atomically installs it to destPath.
func UpdateFromURLVerified(ctx context.Context, rawURL, destPath string, opts UpdateOptions) (*UpdateMeta, error) {
	if _, err := ValidateHTTPSURL(rawURL); err != nil {
		return nil, err
	}
	safeClient := makeSafeHTTPSClient(opts.Client)
	data, err := fetchHTTPSBytes(ctx, &safeClient, rawURL, maxPricingFileBytes, "pricing URL")
	if err != nil {
		return nil, err
	}

	var sigVerified bool
	var keyID string
	shaHex := SHA256Hex(data)
	needSig := opts.VerifySig || strings.TrimSpace(opts.SigFile) != "" || strings.TrimSpace(opts.SigURL) != ""
	if needSig {
		var sigBytes []byte
		switch {
		case strings.TrimSpace(opts.SigFile) != "":
			sigBytes, err = os.ReadFile(strings.TrimSpace(opts.SigFile))
			if err != nil {
				return nil, fmt.Errorf("read pricing signature %s: %w", opts.SigFile, err)
			}
			if len(sigBytes) > maxPricingSigBytes {
				return nil, fmt.Errorf("pricing signature exceeds %d byte limit", maxPricingSigBytes)
			}
		default:
			sigURL := strings.TrimSpace(opts.SigURL)
			if sigURL == "" {
				sigURL = rawURL + ".sig"
			}
			sigBytes, err = fetchHTTPSBytes(ctx, &safeClient, sigURL, maxPricingSigBytes, "pricing signature URL")
			if err != nil {
				return nil, err
			}
		}
		ring, err := resolveKeyRing(opts.PubKeyOverride)
		if err != nil {
			return nil, err
		}
		keyID, shaHex, err = VerifySignature(data, sigBytes, ring)
		if err != nil {
			return nil, fmt.Errorf("pricing signature verification failed: %w", err)
		}
		sigVerified = true
	}

	tbl, err := Parse(data, rawURL)
	if err != nil {
		return nil, err
	}
	if err := writeAtomicFile(destPath, data, 0o600); err != nil {
		return nil, err
	}
	return &UpdateMeta{
		Table:       tbl,
		Data:        data,
		SigVerified: sigVerified,
		KeyID:       keyID,
		SHA256:      shaHex,
	}, nil
}

func writeAtomicFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".aguard-pricing-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
