package wire

import (
	"strings"
	"testing"
)

func TestRewriteRequestModel(t *testing.T) {
	body := []byte(`{"model":"fireworks-nexus/glm-latest","messages":[{"role":"user","content":"hi"}],"max_tokens":1024}`)
	out, eErr := RewriteRequestModel("accounts/fireworks/routers/glm-latest", body, "openai")
	if eErr != nil {
		t.Fatalf("RewriteRequestModel error: %v", eErr)
	}
	if !strings.Contains(string(out), `"model":"accounts/fireworks/routers/glm-latest"`) {
		t.Fatalf("unexpected rewritten body: %s", string(out))
	}
	if !strings.Contains(string(out), `"max_tokens":1024`) {
		t.Fatalf("lost field: %s", string(out))
	}

	prioOut, eErr := PrepareRequest("accounts/fireworks/models/deepseek-v4p1-flash-1214", "priority", body, "openai")
	if eErr != nil {
		t.Fatalf("PrepareRequest priority error: %v", eErr)
	}
	if !strings.Contains(string(prioOut), `"service_tier":"priority"`) || !strings.Contains(string(prioOut), `"model":"accounts/fireworks/models/deepseek-v4p1-flash-1214"`) {
		t.Fatalf("unexpected priority body: %s", string(prioOut))
	}

	// OpenAI Chat: minimal -> none and drop conflicting thinking when reasoning_effort is set.
	conflictBody := []byte(`{"model":"fireworks-nexus/glm-5p3","reasoning_effort":"minimal","thinking":{"type":"enabled","budget_tokens":2048},"messages":[]}`)
	cleanOut, eErr := PrepareRequest("accounts/fireworks/models/glm-5p3", "", conflictBody, "openai")
	if eErr != nil {
		t.Fatalf("PrepareRequest thinking normalization error: %v", eErr)
	}
	if !strings.Contains(string(cleanOut), `"reasoning_effort":"none"`) || strings.Contains(string(cleanOut), `"thinking"`) {
		t.Fatalf("expected minimal->none and thinking dropped, got %s", string(cleanOut))
	}
}

func TestModelRewriterPreservesAutoSubstitution(t *testing.T) {
	rw := NewModelRewriter("fireworks-nexus/glm-5p3", "accounts/fireworks/models/glm-5p3", "glm-5p3")
	got := rw.Apply([]byte(`{"id":"1","model":"accounts/fireworks/models/glm-5p3","choices":[]}`))
	if !strings.Contains(string(got), `"model":"fireworks-nexus/glm-5p3"`) {
		t.Fatalf("expected rewritten wire model, got %s", got)
	}
	gotShort := rw.Apply([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"glm-5p3\"}}\n\n"))
	if !strings.Contains(string(gotShort), `"model":"fireworks-nexus/glm-5p3"`) {
		t.Fatalf("expected rewritten short model, got %s", gotShort)
	}

	autoRW := NewModelRewriter("fireworks-nexus/auto", "auto")
	routed := []byte(`{"id":"2","model":"glm-5p3-flash","choices":[]}`)
	if string(autoRW.Apply(routed)) != string(routed) {
		t.Fatalf("expected real auto substitution to stay untouched, got %s", autoRW.Apply(routed))
	}
}

func TestStreamPassthroughAllFormats(t *testing.T) {
	// OpenAI Chat Completions: bare JSON data payloads, stops on [DONE].
	sp := NewStreamPassthrough("openai")
	evs, done, err := sp.Feed([]byte("data: {\"id\":\"1\",\"choices\":[]}\n\ndata: [DONE]\n\n"))
	if err != nil || !done || len(evs) != 1 || string(evs[0]) != `{"id":"1","choices":[]}` {
		t.Fatalf("openai stream mismatch: evs=%q done=%v err=%v", evs, done, err)
	}

	// Claude Messages: verbatim SSE blocks, stops on message_stop.
	cp := NewStreamPassthrough("claude")
	evs, done, err = cp.Feed([]byte("event: message_start\ndata: {\"type\":\"message_start\"}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
	if err != nil || !done || len(evs) != 2 {
		t.Fatalf("claude stream mismatch: len=%d done=%v err=%v", len(evs), done, err)
	}

	// OpenAI Responses: verbatim SSE blocks, stops on response.completed.
	rp := NewStreamPassthrough("openai-response")
	evs, done, err = rp.Feed([]byte("event: response.created\ndata: {\"type\":\"response.created\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"))
	if err != nil || !done || len(evs) != 2 {
		t.Fatalf("responses stream mismatch: len=%d done=%v err=%v", len(evs), done, err)
	}
}
