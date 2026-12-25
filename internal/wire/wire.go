// Package wire handles native request model rewriting, SSE stream framing for
// CPA's three supported formats (openai, claude, openai-response), response
// model-name prefix restoration, and upstream error classification.
package wire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"fireworks-nexus-cpa/internal/errclass"
)

// RewriteRequestModel replaces the top-level "model" field of a JSON request
// body with wireModel while keeping every other field byte-exact.
func RewriteRequestModel(wireModel string, body []byte, formatLabel string) ([]byte, *errclass.Error) {
	return PrepareRequest(wireModel, "", body, formatLabel)
}

// PrepareRequest rewrites the top-level "model" field to wireModel and, when
// serviceTier is non-empty (e.g. "priority"), sets top-level "service_tier".
func PrepareRequest(wireModel, serviceTier string, body []byte, formatLabel string) ([]byte, *errclass.Error) {
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, errclass.Translation("malformed " + formatLabel + " request JSON: " + err.Error())
	}
	if req == nil {
		return nil, errclass.Translation("malformed request body: JSON null is not a valid request")
	}
	encodedModel, err := json.Marshal(wireModel)
	if err != nil {
		return nil, errclass.Translation("model id cannot be represented as JSON")
	}
	var encodedTier json.RawMessage
	if serviceTier != "" {
		encodedTier, err = json.Marshal(serviceTier)
		if err != nil {
			return nil, errclass.Translation("service_tier cannot be represented as JSON")
		}
	}
	modelSame := false
	if raw, ok := req["model"]; ok && bytes.Equal(raw, encodedModel) {
		modelSame = true
	}
	tierSame := serviceTier == ""
	if !tierSame {
		if raw, ok := req["service_tier"]; ok && bytes.Equal(raw, encodedTier) {
			tierSame = true
		}
	}
	thinkingModified := false
	if formatLabel == "openai" {
		if rawEffort, hasEffort := req["reasoning_effort"]; hasEffort {
			var effort string
			if json.Unmarshal(rawEffort, &effort) == nil && strings.EqualFold(strings.TrimSpace(effort), "minimal") {
				req["reasoning_effort"] = json.RawMessage(`"none"`)
				thinkingModified = true
			}
			// Fireworks rejects Chat Completions requests containing both thinking and reasoning_effort.
			if _, hasThinking := req["thinking"]; hasThinking {
				delete(req, "thinking")
				thinkingModified = true
			}
		}
	}
	if modelSame && tierSame && !thinkingModified {
		return body, nil
	}
	req["model"] = encodedModel
	if serviceTier != "" {
		req["service_tier"] = encodedTier
	}
	out, err := json.Marshal(req)
	if err != nil {
		return nil, errclass.Translation("failed to encode request body")
	}
	return out, nil
}

// UpstreamStatusError parses a Fireworks/OpenAI/Anthropic error response body
// into a redacted classified error.
func UpstreamStatusError(status int, body []byte) *errclass.Error {
	msg := extractErrorMessage(body)
	if msg == "" {
		msg = fmt.Sprintf("upstream returned HTTP %d", status)
	}
	return errclass.FromStatus(status, msg)
}

func extractErrorMessage(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var env struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal(trimmed, &env) == nil {
		if len(env.Error) > 0 {
			var s string
			if json.Unmarshal(env.Error, &s) == nil && strings.TrimSpace(s) != "" {
				return s
			}
			var obj struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			}
			if json.Unmarshal(env.Error, &obj) == nil && strings.TrimSpace(obj.Message) != "" {
				return obj.Message
			}
		}
		if strings.TrimSpace(env.Message) != "" {
			return env.Message
		}
		if strings.TrimSpace(env.Detail) != "" {
			return env.Detail
		}
	}
	if len(trimmed) > 240 {
		return string(trimmed[:240]) + "..."
	}
	return string(trimmed)
}

// StreamPassthrough frames upstream SSE chunks for CPA's downstream StreamEmit.
//   - "openai": emits bare JSON data payloads and stops on [DONE] (CPA adds data: and [DONE]).
//   - "claude": emits verbatim SSE event blocks and stops on message_stop.
//   - "openai-response": emits verbatim SSE event blocks and stops on terminal response events or [DONE].
type StreamPassthrough struct {
	format  string
	lineBuf []byte
	framer  *sseFramer
	done    bool
}

func NewStreamPassthrough(sourceFormat string) *StreamPassthrough {
	sp := &StreamPassthrough{format: sourceFormat}
	if sourceFormat == "claude" || sourceFormat == "openai-response" {
		sp.framer = &sseFramer{}
	}
	return sp
}

func (sp *StreamPassthrough) Feed(chunk []byte) (events [][]byte, done bool, eErr *errclass.Error) {
	switch sp.format {
	case "openai":
		return sp.feedOpenAI(chunk)
	case "claude":
		return sp.feedClaude(chunk)
	case "openai-response":
		return sp.feedResponses(chunk)
	default:
		return nil, false, &errclass.Error{
			Class:   errclass.ClassUnsupported,
			Message: fmt.Sprintf("unsupported source format %q", sp.format),
		}
	}
}

func (sp *StreamPassthrough) feedOpenAI(chunk []byte) ([][]byte, bool, *errclass.Error) {
	sp.lineBuf = append(sp.lineBuf, chunk...)
	var events [][]byte
	for {
		i := bytes.IndexByte(sp.lineBuf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSuffix(string(sp.lineBuf[:i]), "\r")
		sp.lineBuf = sp.lineBuf[i+1:]
		rest, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data := strings.TrimSpace(rest)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			sp.done = true
			break
		}
		// Surface in-stream upstream error objects instead of passing silent failures.
		if bytes.Contains([]byte(data), []byte(`"error"`)) {
			var probe struct {
				Choices []json.RawMessage `json:"choices"`
				Error   *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(data), &probe) == nil && len(probe.Choices) == 0 && probe.Error != nil && probe.Error.Message != "" {
				return events, false, errclass.UpstreamFallback(probe.Error.Message)
			}
		}
		events = append(events, []byte(data))
	}
	return events, sp.done, nil
}

func (sp *StreamPassthrough) feedClaude(chunk []byte) ([][]byte, bool, *errclass.Error) {
	sp.framer.push(chunk)
	var events [][]byte
	for {
		etype, data, raw, ok := sp.framer.next()
		if !ok {
			return events, false, nil
		}
		if etype == "" && data != "" {
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal([]byte(data), &probe) == nil {
				etype = probe.Type
			}
		}
		if etype == "error" {
			return events, false, errclass.UpstreamFallback(extractErrorMessage([]byte(data)))
		}
		if len(raw) > 0 {
			events = append(events, raw)
		}
		if etype == "message_stop" {
			sp.done = true
			return events, true, nil
		}
	}
}

func (sp *StreamPassthrough) feedResponses(chunk []byte) ([][]byte, bool, *errclass.Error) {
	sp.framer.push(chunk)
	var events [][]byte
	for {
		etype, data, raw, ok := sp.framer.next()
		if !ok {
			return events, sp.done, nil
		}
		if strings.TrimSpace(data) == "[DONE]" {
			sp.done = true
			return events, true, nil
		}
		if etype == "" && data != "" {
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal([]byte(data), &probe) == nil {
				etype = probe.Type
			}
		}
		if etype == "error" {
			return events, false, errclass.UpstreamFallback(extractErrorMessage([]byte(data)))
		}
		if len(raw) > 0 {
			events = append(events, raw)
		}
		if etype == "response.completed" || etype == "response.failed" || etype == "response.incomplete" {
			sp.done = true
			return events, true, nil
		}
	}
}

type sseFramer struct {
	buf       []byte
	eventType string
	data      strings.Builder
	sawFrame  bool
	raw       []byte
}

func (f *sseFramer) push(chunk []byte) {
	f.buf = append(f.buf, chunk...)
}

func (f *sseFramer) next() (eventType, data string, raw []byte, ok bool) {
	for {
		i := bytes.IndexByte(f.buf, '\n')
		if i < 0 {
			return "", "", nil, false
		}
		line := f.buf[:i]
		f.buf = f.buf[i+1:]
		f.raw = append(f.raw, line...)
		f.raw = append(f.raw, '\n')
		text := strings.TrimSuffix(string(line), "\r")
		switch {
		case text == "":
			if !f.sawFrame {
				f.raw = nil
				continue
			}
			eventType, data, raw = f.eventType, f.data.String(), f.raw
			f.eventType = ""
			f.data.Reset()
			f.sawFrame = false
			f.raw = nil
			return eventType, data, raw, true
		case strings.HasPrefix(text, ":"):
		case strings.HasPrefix(text, "event:"):
			f.eventType = strings.TrimSpace(strings.TrimPrefix(text, "event:"))
			f.sawFrame = true
		case strings.HasPrefix(text, "data:"):
			if f.data.Len() > 0 {
				f.data.WriteByte('\n')
			}
			f.data.WriteString(strings.TrimPrefix(strings.TrimPrefix(text, "data:"), " "))
			f.sawFrame = true
		}
	}
}

// ModelRewriter restores the prefixed public model ID in response payloads when
// upstream echoes any of the expected upstream IDs (wire ID or short ID).
// Genuine model substitutions (such as `auto` resolving to `glm-5p3`) are left untouched.
type ModelRewriter struct {
	froms [][]byte // JSON string literals including quotes
	to    []byte
}

func NewModelRewriter(publicID string, upstreamIDs ...string) *ModelRewriter {
	if publicID == "" {
		return nil
	}
	to, err := json.Marshal(publicID)
	if err != nil {
		return nil
	}
	var froms [][]byte
	seen := map[string]bool{}
	for _, id := range upstreamIDs {
		id = strings.TrimSpace(id)
		if id == "" || id == publicID || seen[id] {
			continue
		}
		seen[id] = true
		if b, err := json.Marshal(id); err == nil {
			froms = append(froms, b)
		}
	}
	if len(froms) == 0 {
		return nil
	}
	return &ModelRewriter{froms: froms, to: to}
}

var (
	keyModel    = []byte("model")
	keyResponse = []byte("response")
	keyMessage  = []byte("message")
	sseData     = []byte("data:")
)

func (w *ModelRewriter) Apply(payload []byte) []byte {
	if w == nil || len(payload) == 0 {
		return payload
	}
	quickHit := false
	for _, f := range w.froms {
		if bytes.Contains(payload, f[1:]) {
			quickHit = true
			break
		}
	}
	if !quickHit {
		return payload
	}
	var stack [4][2]int
	spans := stack[:0]
	if i := skipSpace(payload, 0); i < len(payload) && payload[i] == '{' {
		if s, e, ok := w.find(payload, i); ok {
			spans = append(spans, [2]int{s, e})
		}
	} else {
		for start := 0; start < len(payload); {
			lineEnd, next := len(payload), len(payload)
			if n := bytes.IndexByte(payload[start:], '\n'); n >= 0 {
				lineEnd, next = start+n, start+n+1
			}
			if bytes.HasPrefix(payload[start:lineEnd], sseData) {
				line := payload[:lineEnd]
				if j := skipSpace(line, start+len(sseData)); j < lineEnd && line[j] == '{' {
					if s, e, ok := w.find(line, j); ok {
						spans = append(spans, [2]int{s, e})
					}
				}
			}
			start = next
		}
	}
	if len(spans) == 0 {
		return payload
	}
	out := make([]byte, 0, len(payload)+len(spans)*len(w.to))
	prev := 0
	for _, sp := range spans {
		out = append(out, payload[prev:sp[0]]...)
		out = append(out, w.to...)
		prev = sp[1]
	}
	return append(out, payload[prev:]...)
}

func (w *ModelRewriter) ApplyAll(events [][]byte) {
	if w == nil {
		return
	}
	for i, evt := range events {
		events[i] = w.Apply(evt)
	}
}

func (w *ModelRewriter) find(b []byte, i int) (int, int, bool) {
	s, e, decided, _, ok := scanModel(b, i, true)
	if !ok || !decided || e <= s {
		return 0, 0, false
	}
	val := b[s:e]
	for _, f := range w.froms {
		if bytes.Equal(val, f) {
			return s, e, true
		}
	}
	return 0, 0, false
}

func scanModel(b []byte, i int, top bool) (vs, ve int, decided bool, next int, ok bool) {
	i++
	for {
		if i = skipSpace(b, i); i >= len(b) {
			return 0, 0, false, 0, false
		}
		if b[i] == '}' {
			return 0, 0, false, i + 1, true
		}
		if b[i] != '"' {
			return 0, 0, false, 0, false
		}
		keyEnd, good := skipString(b, i)
		if !good {
			return 0, 0, false, 0, false
		}
		key := b[i+1 : keyEnd-1]
		if i = skipSpace(b, keyEnd); i >= len(b) || b[i] != ':' {
			return 0, 0, false, 0, false
		}
		if i = skipSpace(b, i+1); i >= len(b) {
			return 0, 0, false, 0, false
		}
		switch {
		case bytes.Equal(key, keyModel):
			if b[i] != '"' {
				return 0, 0, true, 0, true
			}
			end, good := skipString(b, i)
			if !good {
				return 0, 0, false, 0, false
			}
			return i, end, true, end, true
		case top && b[i] == '{' && (bytes.Equal(key, keyResponse) || bytes.Equal(key, keyMessage)):
			s, e, d, n, good := scanModel(b, i, false)
			if !good {
				return 0, 0, false, 0, false
			}
			if d {
				return s, e, true, n, true
			}
			i = n
		default:
			n, good := skipValue(b, i)
			if !good {
				return 0, 0, false, 0, false
			}
			i = n
		}
		if i = skipSpace(b, i); i >= len(b) {
			return 0, 0, false, 0, false
		}
		switch b[i] {
		case ',':
			i++
		case '}':
			return 0, 0, false, i + 1, true
		default:
			return 0, 0, false, 0, false
		}
	}
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func skipString(b []byte, i int) (int, bool) {
	for j := i + 1; j < len(b); j++ {
		switch b[j] {
		case '\\':
			j++
		case '"':
			return j + 1, true
		}
	}
	return 0, false
}

func skipValue(b []byte, i int) (int, bool) {
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(b); j++ {
			switch b[j] {
			case '"':
				end, ok := skipString(b, j)
				if !ok {
					return 0, false
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					return j + 1, true
				}
			}
		}
		return 0, false
	}
	j := i
	for j < len(b) && b[j] != ',' && b[j] != '}' && b[j] != ']' && b[j] != ' ' && b[j] != '\t' && b[j] != '\n' && b[j] != '\r' {
		j++
	}
	return j, j > i
}
