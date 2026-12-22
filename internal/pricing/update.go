package pricing

import (
	"context"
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

// UpdateFromFile validates a local pricing YAML file and atomically installs it to destPath.
func UpdateFromFile(srcPath, destPath string) (*Table, []byte, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read pricing file %s: %w", srcPath, err)
	}
	if len(data) > maxPricingFileBytes {
		return nil, nil, fmt.Errorf("pricing file exceeds %d byte limit", maxPricingFileBytes)
	}
	tbl, err := Parse(data, srcPath)
	if err != nil {
		return nil, nil, err
	}
	if err := writeAtomicFile(destPath, data, 0o600); err != nil {
		return nil, nil, err
	}
	return tbl, data, nil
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
	if _, err := ValidateHTTPSURL(rawURL); err != nil {
		return nil, nil, err
	}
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build pricing request: %w", err)
	}
	resp, err := safeClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch pricing URL %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("fetch pricing URL %s returned HTTP %d", rawURL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPricingFileBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read pricing response: %w", err)
	}
	if len(data) > maxPricingFileBytes {
		return nil, nil, fmt.Errorf("pricing response exceeds %d byte limit", maxPricingFileBytes)
	}
	tbl, err := Parse(data, rawURL)
	if err != nil {
		return nil, nil, err
	}
	if err := writeAtomicFile(destPath, data, 0o600); err != nil {
		return nil, nil, err
	}
	return tbl, data, nil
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
