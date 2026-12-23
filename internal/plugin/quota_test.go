package plugin

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestFetchQuotaAndUserCaching(t *testing.T) {
	var verifyCalls atomic.Int32
	var usersCalls atomic.Int32

	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		if method != pluginabi.MethodHostHTTPDo {
			return okEnvelope(struct{}{}), nil
		}
		var req hostHTTPReq
		_ = json.Unmarshal(payload, &req)
		switch {
		case strings.HasSuffix(req.URL, "/verifyApiKey"):
			verifyCalls.Add(1)
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Headers: http.Header{
					"X-Fireworks-Account-Id":      {"accounts/acct-123"},
					"X-Fireworks-Developer-Email": {"dev@example.com"},
				},
			}), nil
		case strings.Contains(req.URL, "/v1/accounts/acct-123/users?"):
			usersCalls.Add(1)
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"users":[{"name":"accounts/acct-123/users/u-456"}]}`),
			}), nil
		case strings.HasSuffix(req.URL, "/v1/accounts/acct-123/users/u-456/nexusPlanUsage"):
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body: []byte(`{
					"rollingWindow":{"usedPercent":12.5,"startTime":"2026-12-23T00:00:00Z","endTime":"2026-12-23T05:00:00Z"},
					"monthly":{"usedPercent":25.0,"startTime":"2026-12-01T00:00:00Z","endTime":"2027-01-01T00:00:00Z"}
				}`),
			}), nil
		case strings.Contains(req.URL, "/v1/accounts/acct-123/nexusPlans"):
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"nexusPlans":[{"state":"ACTIVE","tier":"PRO"}]}`),
			}), nil
		default:
			return okEnvelope(pluginapi.HTTPResponse{StatusCode: http.StatusNotFound}), nil
		}
	})

	mgr := NewManager(bridge)
	req := pluginapi.QuotaFetchRequest{
		Provider:   ProviderID,
		Attributes: map[string]string{"api_key": "fw_live_test_12345678"},
	}

	resp, err := mgr.FetchQuota(context.Background(), req)
	if err != nil {
		t.Fatalf("FetchQuota error: %v", err)
	}
	if resp.Subscription == nil || resp.Subscription.Plan != "Pro" {
		t.Fatalf("unexpected plan: %+v", resp.Subscription)
	}
	if len(resp.Groups) != 1 || len(resp.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected buckets: %+v", resp.Groups)
	}
	b0, b1 := resp.Groups[0].Buckets[0], resp.Groups[0].Buckets[1]
	if b0.Window != "rolling" || math.Abs(b0.RemainingFraction-0.875) > 1e-6 || b0.ResetTime != "2026-12-23T05:00:00Z" {
		t.Fatalf("unexpected rolling bucket: %+v", b0)
	}
	if b1.Window != "monthly" || math.Abs(b1.RemainingFraction-0.75) > 1e-6 || b1.ResetTime != "2027-01-01T00:00:00Z" {
		t.Fatalf("unexpected monthly bucket: %+v", b1)
	}

	// Second call should reuse cached user identity.
	if _, err := mgr.FetchQuota(context.Background(), req); err != nil {
		t.Fatalf("second FetchQuota error: %v", err)
	}
	if verifyCalls.Load() != 1 || usersCalls.Load() != 1 {
		t.Fatalf("expected identity lookup cached (verify=%d, users=%d)", verifyCalls.Load(), usersCalls.Load())
	}
}

func TestParsePlanLabel(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"PRO"}]}`, "Pro"},
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"PRO","level":"STANDARD"}]}`, "Pro"},
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"PRO","level":"LEVEL_UNSPECIFIED"}]}`, "Pro"},
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"PRO","level":"ULTRA"}]}`, "Ultra"},
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"TEAMS"}]}`, "Team"},
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"TEAMS","level":"STANDARD"}]}`, "Team"},
		{`{"nexusPlans":[{"state":"ACTIVE","tier":"TEAMS","level":"ULTRA"}]}`, "Team Ultra"},
		{`{"nexusPlans":[{"state":"CANCELING","level":"ULTRA"}]}`, "Ultra"},
		{`{"nexusPlans":[{"state":"ENDED","tier":"PRO"},{"state":"ACTIVE","tier":"ENTERPRISE","level":"STANDARD"}]}`, "Enterprise"},
		{`{"nexusPlans":[{"state":"ACTIVE","level":"STANDARD"}]}`, "Standard"},
		{`{}`, "Nexus"},
	}
	for _, tc := range cases {
		if got := parsePlanLabel([]byte(tc.body)); got != tc.want {
			t.Fatalf("parsePlanLabel(%s) = %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestNormalizeNexusQuotaNullRollingWindow(t *testing.T) {
	for _, body := range []string{
		`{"monthly":{"usedPercent":12,"endTime":"2027-01-23T00:00:00Z"},"rollingWindow":null}`,
		`{"monthly":{"usedPercent":12,"endTime":"2027-01-23T00:00:00Z"},"rollingWindow":{}}`,
	} {
		resp, err := normalizeNexusQuota([]byte(body), "Pro")
		if err != nil {
			t.Fatalf("normalizeNexusQuota(%s) error: %v", body, err)
		}
		if len(resp.Groups) != 1 || len(resp.Groups[0].Buckets) != 2 {
			t.Fatalf("normalizeNexusQuota(%s) unexpected buckets: %+v", body, resp.Groups)
		}
		b0, b1 := resp.Groups[0].Buckets[0], resp.Groups[0].Buckets[1]
		if b0.Window != "rolling" || b0.RemainingFraction != 1.0 || b0.ResetTime != "" {
			t.Fatalf("normalizeNexusQuota(%s) unexpected rolling bucket: %+v", body, b0)
		}
		if b1.Window != "monthly" || math.Abs(b1.RemainingFraction-0.88) > 1e-6 || b1.ResetTime != "2027-01-23T00:00:00Z" {
			t.Fatalf("normalizeNexusQuota(%s) unexpected monthly bucket: %+v", body, b1)
		}
	}
	if _, err := normalizeNexusQuota([]byte(`{}`), "Pro"); err == nil {
		t.Fatal("expected error for empty quota response {}")
	}
}

func TestNormalizeNexusQuotaRejectsInvalid(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"rollingWindow":{"usedPercent":150}}`,
		`{"monthly":{"usedPercent":-1}}`,
		`{"monthly":{"usedPercent":10,"endTime":"not-a-date"}}`,
	} {
		if _, err := normalizeNexusQuota([]byte(body), "Pro"); err == nil {
			t.Fatalf("expected error for %s", body)
		}
	}
}

func TestFetchQuotaInvalidatesUserCacheOn401(t *testing.T) {
	var verifyCalls atomic.Int32
	var rejectUsage atomic.Bool

	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		var req hostHTTPReq
		_ = json.Unmarshal(payload, &req)
		switch {
		case strings.HasSuffix(req.URL, "/verifyApiKey"):
			verifyCalls.Add(1)
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Headers: http.Header{
					"X-Fireworks-Account-Id":      {"acct-1"},
					"X-Fireworks-Developer-Email": {"u@example.com"},
				},
			}), nil
		case strings.Contains(req.URL, "/v1/accounts/acct-1/users?"):
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"users":[{"name":"accounts/acct-1/users/u-1"}]}`),
			}), nil
		case strings.HasSuffix(req.URL, "/nexusPlanUsage"):
			if rejectUsage.Load() {
				return okEnvelope(pluginapi.HTTPResponse{StatusCode: http.StatusUnauthorized}), nil
			}
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"rollingWindow":{"usedPercent":10,"endTime":"2026-12-23T05:00:00Z"}}`),
			}), nil
		case strings.Contains(req.URL, "/nexusPlans"):
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"nexusPlans":[{"state":"ACTIVE","tier":"TEAMS"}]}`),
			}), nil
		default:
			return okEnvelope(pluginapi.HTTPResponse{StatusCode: http.StatusNotFound}), nil
		}
	})

	mgr := NewManager(bridge)
	req := pluginapi.QuotaFetchRequest{
		Provider:   ProviderID,
		Attributes: map[string]string{"api_key": "fw_cache_inv_12345678"},
	}

	if _, err := mgr.FetchQuota(context.Background(), req); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	rejectUsage.Store(true)
	if _, err := mgr.FetchQuota(context.Background(), req); err == nil {
		t.Fatal("expected error on 401")
	}
	rejectUsage.Store(false)
	if _, err := mgr.FetchQuota(context.Background(), req); err != nil {
		t.Fatalf("third fetch after cache invalidation: %v", err)
	}
	if verifyCalls.Load() != 2 {
		t.Fatalf("expected verifyApiKey called twice after 401 invalidation, got %d", verifyCalls.Load())
	}
}
