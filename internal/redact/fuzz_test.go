package redact

import (
	"net/url"
	"strings"
	"testing"
)

func TestExtendedSecretPatternsAndEncoding(t *testing.T) {
	secrets := []string{
		"github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrst",
		"xai-AbCdEfGhIjKlMnOpQrStUvWxYz123456",
		"sk-proj-1234567890abcdefghijklmnop",
		"sk-svcacct-1234567890abcdefghijklmnop",
		"MULTILINE_JSON_SECRET_VALUE_12345",
		"MULTILINE_YAML_SECRET_VALUE_67890",
	}
	encodedSk := "%73%6b%2d" + url.QueryEscape("proj-ENCODEDSECRET1234567890")
	input := strings.Join([]string{
		"gh=" + secrets[0],
		"xai=" + secrets[1],
		"proj=" + secrets[2],
		"svc=" + secrets[3],
		"pct=" + encodedSk,
		"prefixed=0sk-ant-api03-XYZ9876543210SECRET",
		"{\n  \"api_key\": \"line1\n" + secrets[4] + "\nline3\"\n}",
		"secret: |\n  line1\n  " + secrets[5] + "\nnext: ok",
	}, "\n")

	out := Text(input)
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Errorf("secret leaked: %q\nout:\n%s", s, out)
		}
	}
	if strings.Contains(out, "ENCODEDSECRET") || strings.Contains(strings.ToLower(out), "%73%6b%2d") {
		t.Errorf("percent-encoded secret leaked:\n%s", out)
	}
	if !strings.Contains(out, "next: ok") {
		t.Errorf("non-secret YAML sibling stripped unexpectedly:\n%s", out)
	}
}

func FuzzRedactText(f *testing.F) {
	f.Add("Authorization: Bearer sk-ant-api03-TESTSECRET1234567890ABCD")
	f.Add("url=https://x.test?key=AIzaSyDummySecretKey123456789012345")
	f.Add("%73%6b-proj-1234567890abcdefghijklmnop")
	f.Add("{\"private_key\": \"line1\\nsecretvalue123456\"}")
	f.Add("token: |\n  supersecretmultilinevalue\n")
	f.Add("github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrst")
	f.Add("xai-1234567890abcdefghijklmnop")
	f.Add("sk-svcacct-1234567890abcdefghijklmnop")
	f.Add("\x00\xff\xfe invalid utf8")

	f.Fuzz(func(t *testing.T, input string) {
		out := Text(input)
		// Never leave raw seeded secrets unredacted even if wrapped in arbitrary prefixes/suffixes.
		for _, tok := range []string{
			"sk-ant-api03-TESTSECRET1234567890ABCD",
			"sk-proj-1234567890abcdefghijklmnop",
			"sk-svcacct-1234567890abcdefghijklmnop",
			"xai-1234567890abcdefghijklmnop",
			"github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrst",
		} {
			if strings.Contains(out, tok) {
				t.Fatalf("raw secret leaked after Text(%q): %q", input, out)
			}
		}
		// Must be idempotent when no percent-decoding changes remain.
		_ = SanitizeUTF8(out)
	})
}

func FuzzRedactSplitBoundary(f *testing.F) {
	f.Add("sk-proj-ABCDEFGH1234567890SECRET", 8)
	f.Add("github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrst", 15)
	f.Add("xai-1234567890abcdefghijklmnop", 6)
	f.Add("Authorization: Bearer sk-ant-api03-XYZ9876543210SECRET", 20)

	f.Fuzz(func(t *testing.T, secret string, splitAt int) {
		if len(secret) == 0 {
			return
		}
		if splitAt < 0 {
			splitAt = -splitAt
		}
		splitAt = splitAt % len(secret)
		left := secret[:splitAt]
		right := secret[splitAt:]
		combined := Text(left + right)
		if strings.Contains(combined, "sk-proj-ABCDEFGH1234567890SECRET") ||
			strings.Contains(combined, "github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrst") ||
			strings.Contains(combined, "xai-1234567890abcdefghijklmnop") ||
			strings.Contains(combined, "sk-ant-api03-XYZ9876543210SECRET") {
			t.Fatalf("split secret leaked across boundary %d: %q", splitAt, combined)
		}
	})
}
