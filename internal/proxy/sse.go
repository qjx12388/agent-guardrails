package proxy

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

const (
	UsageExact     = "exact"
	UsageEstimated = "estimated"
)

// UsageAccumulator extracts token usage incrementally from SSE events or non-streaming JSON
// without buffering the entire response body.
type UsageAccumulator struct {
	provider   string
	isSSE      bool
	model      string
	usage      pricing.Usage
	seenUsage  bool
	partial    []byte
	deltaBytes int64
	jsonBuf    bytes.Buffer // only populated for non-SSE JSON responses (bounded)
	jsonCapped bool
	eventName  string
}

const maxNonSSECapture = 8 * 1024 * 1024

// NewUsageAccumulator builds a streaming accumulator for the given provider and content type.
func NewUsageAccumulator(provider string, isSSE bool, fallbackModel string) *UsageAccumulator {
	return &UsageAccumulator{
		provider: strings.ToLower(provider),
		isSSE:    isSSE,
		model:    fallbackModel,
	}
}

// Feed consumes an arbitrary chunk straight off the upstream body reader (handling TCP splits).
func (a *UsageAccumulator) Feed(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	if !a.isSSE {
		if !a.jsonCapped {
			if a.jsonBuf.Len()+len(chunk) <= maxNonSSECapture {
				_, _ = a.jsonBuf.Write(chunk)
			} else {
				a.jsonCapped = true
			}
		}
		a.deltaBytes += int64(len(chunk))
		return
	}

	a.partial = append(a.partial, chunk...)
	for {
		idx := bytes.IndexByte(a.partial, '\n')
		if idx < 0 {
			// Guard against pathological unbounded lines without newline.
			if len(a.partial) > 2*1024*1024 {
				a.deltaBytes += int64(len(a.partial))
				a.partial = a.partial[:0]
			}
			break
		}
		line := strings.TrimRight(string(a.partial[:idx]), "\r")
		a.partial = a.partial[idx+1:]
		a.processSSELine(line)
	}
}

// Finalize flushes any remaining buffered line / non-SSE JSON body and returns extracted usage.
func (a *UsageAccumulator) Finalize(requestBodyBytes int) (pricing.Usage, string, string) {
	if a.isSSE {
		if len(a.partial) > 0 {
			a.processSSELine(strings.TrimRight(string(a.partial), "\r"))
			a.partial = a.partial[:0]
		}
	} else if a.jsonBuf.Len() > 0 && !a.jsonCapped {
		a.parseJSONPayload(a.jsonBuf.Bytes())
	}

	if a.seenUsage {
		return a.usage, UsageExact, a.model
	}

	// Conservative byte-ratio fallback (chars / 4) when stream drops or provider omits usage.
	inEst := int64((requestBodyBytes + 3) / 4)
	if requestBodyBytes > 0 && inEst < 1 {
		inEst = 1
	}
	outBytes := a.deltaBytes
	outEst := int64((outBytes + 3) / 4)
	if outBytes > 0 && outEst < 1 {
		outEst = 1
	}
	return pricing.Usage{
		InputTokens:  inEst,
		OutputTokens: outEst,
	}, UsageEstimated, a.model
}

func (a *UsageAccumulator) processSSELine(line string) {
	if line == "" {
		a.eventName = ""
		return
	}
	if strings.HasPrefix(line, "event:") {
		a.eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		return
	}
	if !strings.HasPrefix(line, "data:") {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if payload == "" || payload == "[DONE]" {
		return
	}
	a.deltaBytes += int64(len(payload))
	a.parseJSONPayload([]byte(payload))
}

func (a *UsageAccumulator) parseJSONPayload(data []byte) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return
	}
	if m := strField(raw, "model"); m != "" {
		a.model = m
	}
	if mv := strField(raw, "modelVersion"); mv != "" {
		a.model = mv
	}

	switch a.provider {
	case "anthropic":
		a.parseAnthropic(raw)
	case "gemini":
		a.parseGemini(raw)
	default:
		a.parseOpenAI(raw)
	}
}

func (a *UsageAccumulator) parseOpenAI(raw map[string]any) {
	// OpenAI Responses API: response.completed wraps {"type":"response.completed","response":{"model":"...","usage":{...}}}
	if respObj, ok := mapField(raw, "response"); ok {
		if m := strField(respObj, "model"); m != "" {
			a.model = m
		}
		if u, ok := mapField(respObj, "usage"); ok {
			a.applyOpenAIUsage(u)
		}
	}
	// OpenAI Chat Completions (and direct Responses JSON)
	if u, ok := mapField(raw, "usage"); ok {
		a.applyOpenAIUsage(u)
	}
}

func (a *UsageAccumulator) applyOpenAIUsage(u map[string]any) {
	if len(u) == 0 {
		return
	}
	if v, ok := intField(u, "prompt_tokens"); ok {
		a.usage.InputTokens = v
		a.seenUsage = true
	} else if v, ok := intField(u, "input_tokens"); ok {
		a.usage.InputTokens = v
		a.seenUsage = true
	}
	if v, ok := intField(u, "completion_tokens"); ok {
		a.usage.OutputTokens = v
		a.seenUsage = true
	} else if v, ok := intField(u, "output_tokens"); ok {
		a.usage.OutputTokens = v
		a.seenUsage = true
	}
	if det, ok := mapField(u, "prompt_tokens_details"); ok {
		if v, ok := intField(det, "cached_tokens"); ok {
			a.usage.CacheReadTokens = v
		}
	}
	if det, ok := mapField(u, "input_tokens_details"); ok {
		if v, ok := intField(det, "cached_tokens"); ok {
			a.usage.CacheReadTokens = v
		}
	}
	if det, ok := mapField(u, "completion_tokens_details"); ok {
		if v, ok := intField(det, "reasoning_tokens"); ok {
			a.usage.ReasoningTokens = v
		}
	}
	if det, ok := mapField(u, "output_tokens_details"); ok {
		if v, ok := intField(det, "reasoning_tokens"); ok {
			a.usage.ReasoningTokens = v
		}
	}
}

func (a *UsageAccumulator) parseAnthropic(raw map[string]any) {
	// message_start event: {"type":"message_start","message":{"model":"...","usage":{...}}}
	if msgObj, ok := mapField(raw, "message"); ok {
		if m := strField(msgObj, "model"); m != "" {
			a.model = m
		}
		if u, ok := mapField(msgObj, "usage"); ok {
			a.applyAnthropicUsage(u)
		}
	}
	// message_delta event or non-streaming response: {"usage":{...}}
	if u, ok := mapField(raw, "usage"); ok {
		a.applyAnthropicUsage(u)
	}
}

func (a *UsageAccumulator) applyAnthropicUsage(u map[string]any) {
	if len(u) == 0 {
		return
	}
	if v, ok := intField(u, "input_tokens"); ok {
		a.usage.InputTokens = v
		a.seenUsage = true
	}
	if v, ok := intField(u, "cache_creation_input_tokens"); ok {
		a.usage.CacheWriteTokens = v
		a.seenUsage = true
	}
	if v, ok := intField(u, "cache_read_input_tokens"); ok {
		a.usage.CacheReadTokens = v
		a.seenUsage = true
	}
	if v, ok := intField(u, "output_tokens"); ok {
		// Anthropic reports cumulative output_tokens in message_delta; take latest/max.
		if v >= a.usage.OutputTokens {
			a.usage.OutputTokens = v
		}
		a.seenUsage = true
	}
}

func (a *UsageAccumulator) parseGemini(raw map[string]any) {
	u, ok := mapField(raw, "usageMetadata")
	if !ok || len(u) == 0 {
		return
	}
	if v, ok := intField(u, "promptTokenCount"); ok {
		a.usage.InputTokens = v
		a.seenUsage = true
	}
	if v, ok := intField(u, "candidatesTokenCount"); ok {
		a.usage.OutputTokens = v
		a.seenUsage = true
	}
	if v, ok := intField(u, "cachedContentTokenCount"); ok {
		a.usage.CacheReadTokens = v
	}
	if v, ok := intField(u, "thoughtsTokenCount"); ok {
		a.usage.ReasoningTokens = v
	}
}

func mapField(m map[string]any, key string) (map[string]any, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, false
	}
	sub, ok := v.(map[string]any)
	return sub, ok
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func intField(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case json.Number:
		iv, err := n.Int64()
		return iv, err == nil
	default:
		return 0, false
	}
}
