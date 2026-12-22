package redact

import (
	"net/http"
	"strings"
	"testing"
)

func TestTextAndSecrets(t *testing.T) {
	secrets := []string{
		"sk-ant-api03-TESTSECRET1234567890ABCD",
		"sk-proj-9876543210ZYXWVUTSRQPONM",
		"AIzaSyDummySecretKey123456789012345",
		"ghp_1234567890abcdefghijklmnopqrstuv",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"MYCOOKIEVALUE123",
	}
	input := strings.Join([]string{
		"Authorization: Bearer " + secrets[0],
		"x-api-key: " + secrets[1],
		"X-Goog-Api-Key: " + secrets[2],
		"Cookie: session=" + secrets[5],
		"POST https://generativelanguage.googleapis.com/v1beta/models/gemini:generateContent?key=" + secrets[2] + "&token=tok123&alt=sse",
		"token leak " + secrets[3],
		"jwt " + secrets[4],
		"raw binary \x00\x01\xff\xfe end",
	}, "\n")

	out := Text(input)
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Errorf("secret leaked in redacted output: %q\nfull output:\n%s", s, out)
		}
	}
	if strings.Contains(out, "tok123") {
		t.Errorf("query token leaked:\n%s", out)
	}
	if !strings.Contains(out, "alt=sse") {
		t.Errorf("non-sensitive query param should remain:\n%s", out)
	}
	if strings.ContainsRune(out, '\x00') {
		t.Errorf("control byte not sanitized:\n%q", out)
	}
}

func TestHeadersAndURLAndArgs(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "Bearer sk-ant-api03-SUPERSECRET123456789")
	h.Set("X-Goog-Api-Key", "AIzaSyDummySecretKey123456789012345")
	h.Set("Content-Type", "application/json")
	rh := Headers(h)
	if rh["Authorization"] != Placeholder || rh["X-Goog-Api-Key"] != Placeholder {
		t.Fatalf("expected sensitive headers redacted: %#v", rh)
	}
	if rh["Content-Type"] != "application/json" {
		t.Fatalf("expected Content-Type preserved: %#v", rh)
	}

	u := URL("https://example.com/v1?key=AIzaSyDummySecretKey123456789012345&client_secret=sec999&mode=fast")
	if strings.Contains(u, "AIzaSy") || strings.Contains(u, "sec999") || !strings.Contains(u, "mode=fast") {
		t.Fatalf("unexpected redacted URL: %s", u)
	}

	args := Args([]string{"--api-key", "supersecret", "--token=abc123", "normal-arg"})
	if args[1] != Placeholder || args[2] != "--token="+Placeholder || args[3] != "normal-arg" {
		t.Fatalf("unexpected redacted args: %#v", args)
	}
}
