package errclass

import (
	"strings"
	"testing"
)

func TestRedactSecrets(t *testing.T) {
	in := `failed Bearer fw_secretToken123456 with x-api-key: sk-ant-987654321 and ?api_key=abc123456`
	out := Redact(in)
	for _, secret := range []string{"fw_secretToken123456", "sk-ant-987654321", "abc123456"} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked in %q", secret, out)
		}
	}
	if Redact(out) != out {
		t.Fatalf("Redact is not idempotent: %q vs %q", out, Redact(out))
	}
}

func TestFromStatusClassification(t *testing.T) {
	if e := FromStatus(401, "invalid key fw_secret123456"); e.Class != ClassAuth || !e.Retryable || strings.Contains(e.Message, "fw_secret") {
		t.Fatalf("unexpected 401: %+v", e)
	}
	if e := FromStatus(429, "monthly plan limit reached"); e.Class != ClassQuota || !e.Retryable {
		t.Fatalf("unexpected 429 quota: %+v", e)
	}
	if e := FromStatus(429, "too many requests"); e.Class != ClassRateLimit || !e.Retryable {
		t.Fatalf("unexpected 429 rate limit: %+v", e)
	}
	if e := FromStatus(404, "model not found"); e.Class != ClassInvalidModel || e.Retryable {
		t.Fatalf("unexpected 404: %+v", e)
	}
	if e := FromStatus(503, "overloaded"); e.Class != ClassUpstream || !e.Retryable {
		t.Fatalf("unexpected 503: %+v", e)
	}
}
