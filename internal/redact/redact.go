package redact

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const Placeholder = "[REDACTED]"

var sensitiveHeaders = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"x-api-key":           {},
	"api-key":             {},
	"cookie":              {},
	"set-cookie":          {},
	"x-goog-api-key":      {},
}

var sensitiveQueryParams = map[string]struct{}{
	"key":           {},
	"api_key":       {},
	"token":         {},
	"access_token":  {},
	"client_secret": {},
	"code":          {},
}

var (
	reHeaderLine       = regexp.MustCompile(`(?im)\b(authorization|proxy-authorization|x-api-key|api-key|x-goog-api-key|cookie|set-cookie)\s*[:=]\s*([^\r\n]+)`)
	reBearer           = regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reQueryParam       = regexp.MustCompile(`(?i)([?&;](?:key|api_key|token|access_token|client_secret|code)=)([^&#\s"']+)`)
	reJWT              = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
	reSkAnt            = regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{16,}`)
	reSkProj           = regexp.MustCompile(`sk-proj-[A-Za-z0-9_-]{16,}`)
	reSkSvcAcct        = regexp.MustCompile(`sk-svcacct-[A-Za-z0-9_-]{16,}`)
	reSk               = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)
	reXAI              = regexp.MustCompile(`xai-[A-Za-z0-9_-]{16,}`)
	reAIza             = regexp.MustCompile(`AIza[A-Za-z0-9_-]{20,}`)
	reGhp              = regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`)
	reGitHubPAT        = regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`)
	reMultilineJSON    = regexp.MustCompile(`(?is)("(?:api[_-]?key|x-api-key|x-goog-api-key|access[_-]?token|client[_-]?secret|private[_-]?key|secret|token|password|authorization|cookie)"\s*:\s*")((?:\\.|[^"\\])*)(")`)
	reYAMLBlockSecret  = regexp.MustCompile(`(?im)^([ \t]*(?:api[_-]?key|x-api-key|x-goog-api-key|access[_-]?token|client[_-]?secret|private[_-]?key|secret|token|password|authorization|cookie)[ \t]*:[ \t]*[|>][+-]?[ \t]*\r?\n)((?:[ \t]+[^\r\n]*\r?\n?)+)`)
	rePercentToken     = regexp.MustCompile(`[^\s"'&;?#]+%[0-9a-fA-F]{2}[^\s"'&;?#]*`)
	reFlagSecret       = regexp.MustCompile(`(?i)(--?(?:api[-_]?key|token|secret|password|auth)(?:=|\s+))([^\s"']+)`)
)

// SanitizeUTF8 replaces invalid UTF-8 sequences and strips non-printable control
// bytes (preserving \t, \n, \r) so binary stderr cannot corrupt JSONL logs.
func SanitizeUTF8(s string) string {
	if utf8.ValidString(s) && !hasControlBytes(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteByte('?')
			i++
			continue
		}
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			b.WriteByte(' ')
			i += size
			continue
		}
		if r == 0x7f {
			b.WriteByte(' ')
			i += size
			continue
		}
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

func hasControlBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 0x20 && c != '\n' && c != '\r' && c != '\t') || c == 0x7f {
			return true
		}
	}
	return false
}

func redactRawPatterns(s string) string {
	out := reMultilineJSON.ReplaceAllString(s, "${1}"+Placeholder+"${3}")
	out = reYAMLBlockSecret.ReplaceAllString(out, "${1}  "+Placeholder+"\n")
	out = reHeaderLine.ReplaceAllString(out, "${1}: "+Placeholder)
	out = reBearer.ReplaceAllString(out, "${1} "+Placeholder)
	out = reQueryParam.ReplaceAllString(out, "${1}"+Placeholder)
	out = reJWT.ReplaceAllString(out, Placeholder)
	out = reSkAnt.ReplaceAllString(out, Placeholder)
	out = reSkProj.ReplaceAllString(out, Placeholder)
	out = reSkSvcAcct.ReplaceAllString(out, Placeholder)
	out = reSk.ReplaceAllString(out, Placeholder)
	out = reXAI.ReplaceAllString(out, Placeholder)
	out = reAIza.ReplaceAllString(out, Placeholder)
	out = reGhp.ReplaceAllString(out, Placeholder)
	out = reGitHubPAT.ReplaceAllString(out, Placeholder)
	return out
}

func redactPercentEncoded(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	return rePercentToken.ReplaceAllStringFunc(s, func(tok string) string {
		decoded := tok
		changed := false
		for i := 0; i < 2; i++ {
			next, err := url.PathUnescape(decoded)
			if err != nil || next == decoded {
				break
			}
			decoded = next
			changed = true
		}
		if !changed {
			return tok
		}
		red := redactRawPatterns(decoded)
		if red != decoded {
			return Placeholder
		}
		return tok
	})
}

// Text sanitizes UTF-8 and redacts known headers, query parameters, Bearer
// values, JWTs, multiline JSON/YAML secret values, percent-encoded secrets,
// and provider API key shapes from arbitrary text.
func Text(s string) string {
	if s == "" {
		return ""
	}
	out := SanitizeUTF8(s)
	out = redactRawPatterns(out)
	out = redactPercentEncoded(out)
	return out
}

// Args redacts values following secret-looking CLI flags and applies Text redaction.
func Args(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	redactNext := false
	for i, a := range args {
		if redactNext {
			out[i] = Placeholder
			redactNext = false
			continue
		}
		low := strings.ToLower(a)
		if isSecretFlagName(low) {
			out[i] = a
			redactNext = true
			continue
		}
		if idx := strings.IndexByte(a, '='); idx > 0 && isSecretFlagName(strings.ToLower(a[:idx])) {
			out[i] = a[:idx+1] + Placeholder
			continue
		}
		out[i] = Text(reFlagSecret.ReplaceAllString(a, "${1}"+Placeholder))
	}
	return out
}

func isSecretFlagName(low string) bool {
	switch low {
	case "--api-key", "--api_key", "-api-key", "--token", "--access-token", "--secret", "--password", "--auth", "--client-secret":
		return true
	default:
		return false
	}
}

// URL redacts sensitive query parameters from a raw URL string and applies Text.
func URL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return Text(rawURL)
	}
	if u.RawQuery != "" {
		u.RawQuery = RawQuery(u.RawQuery)
	}
	if u.User != nil {
		u.User = url.User(Placeholder)
	}
	return Text(u.String())
}

// RawQuery redacts sensitive query parameters while preserving order and format.
func RawQuery(q string) string {
	if q == "" {
		return ""
	}
	parts := strings.Split(q, "&")
	for i, p := range parts {
		if p == "" {
			continue
		}
		k, _, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		decoded, err := url.QueryUnescape(k)
		if err != nil {
			decoded = k
		}
		if _, sensitive := sensitiveQueryParams[strings.ToLower(decoded)]; sensitive {
			parts[i] = k + "=" + Placeholder
		} else {
			parts[i] = Text(p)
		}
	}
	return strings.Join(parts, "&")
}

// Headers returns a redacted copy of HTTP headers suitable for logging.
func Headers(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		if _, sensitive := sensitiveHeaders[strings.ToLower(k)]; sensitive {
			out[k] = Placeholder
			continue
		}
		out[k] = Text(strings.Join(vals, ", "))
	}
	return out
}

// Value recursively redacts strings, slices, and maps (including header-like keys).
func Value(v any) any {
	switch x := v.(type) {
	case string:
		return Text(x)
	case []string:
		cp := make([]string, len(x))
		for i, s := range x {
			cp[i] = Text(s)
		}
		return cp
	case map[string]string:
		cp := make(map[string]string, len(x))
		for k, s := range x {
			if IsSensitiveKey(k) {
				cp[k] = Placeholder
			} else {
				cp[k] = Text(s)
			}
		}
		return cp
	case map[string]any:
		cp := make(map[string]any, len(x))
		for k, val := range x {
			if IsSensitiveKey(k) {
				cp[k] = Placeholder
			} else {
				cp[k] = Value(val)
			}
		}
		return cp
	case []any:
		cp := make([]any, len(x))
		for i, item := range x {
			cp[i] = Value(item)
		}
		return cp
	default:
		return v
	}
}

// IsSensitiveKey reports whether a header/map/query key name should always be redacted.
func IsSensitiveKey(k string) bool {
	lk := strings.ToLower(k)
	if _, ok := sensitiveHeaders[lk]; ok {
		return true
	}
	if _, ok := sensitiveQueryParams[lk]; ok {
		return true
	}
	return false
}
