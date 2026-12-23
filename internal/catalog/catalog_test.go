package catalog

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/config"
)

type fakeClient func(ctx context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)

func (f fakeClient) Do(ctx context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	return f(ctx, req)
}

func TestRefreshPaginatedAndNormalized(t *testing.T) {
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	page1 := `{
		"data": [
			{
				"name": "accounts/fireworks/models/glm-5p3",
				"display_name": "GLM 5.3",
				"serverless_mode": "standard",
				"use_cases": ["coding"],
				"context_length": 202752,
				"supports_image_input": false,
				"aliases": ["accounts/fireworks/routers/glm-latest", "accounts/fireworks/routers/glm-fast-latest"]
			},
			{
				"name": "accounts/fireworks/models/glm-5p3",
				"serverless_mode": "fast",
				"usage_identifier": "accounts/fireworks/routers/glm-5p3-fast",
				"use_cases": ["coding"]
			},
			{
				"name": "accounts/fireworks/models/deepseek-v4-flash",
				"serverless_mode": "flex",
				"usage_identifier": "accounts/fireworks/routers/deepseek-v4-flash-flex",
				"use_cases": []
			},
			{
				"name": "accounts/fireworks/models/deepseek-v4-flash",
				"serverless_mode": "flex-spot",
				"usage_identifier": "accounts/fireworks/routers/deepseek-v4-flash-flex-spot",
				"use_cases": []
			},
			{
				"name": "accounts/fireworks/models/deepseek-v4-flash",
				"serverless_mode": "priority",
				"use_cases": []
			},
			{
				"name": "accounts/fireworks/models/deepseek-v4-flash",
				"serverless_mode": "ultrafast",
				"usage_identifier": "accounts/fireworks/routers/deepseek-v4-flash-ultrafast",
				"use_cases": []
			},
			{
				"name": "accounts/fireworks/models/deepseek-v4-flash",
				"serverless_mode": "standard",
				"use_cases": ["coding"],
				"context_length": 163840
			},
			{
				"name": "accounts/fireworks/models/audio-whisper",
				"serverless_mode": "standard",
				"use_cases": ["audio"]
			},
			{
				"name": "accounts/fireworks/models/spot-only",
				"serverless_mode": "spot",
				"use_cases": ["coding"]
			}
		],
		"nextPageToken": "p2"
	}`
	page2 := `{
		"data": [
			{
				"name": "accounts/fireworks/models/kimi-k3",
				"display_name": "Kimi K3",
				"serverless_mode": "standard",
				"use_cases": ["coding"],
				"context_length": 262144,
				"supports_image_input": true,
				"aliases": ["accounts/fireworks/routers/kimi-latest"]
			},
			{
				"kind": "router",
				"usage_identifier": "accounts/fireworks/routers/auto-instant"
			}
		]
	}`

	calls := 0
	client := fakeClient(func(_ context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		calls++
		if strings.Contains(req.URL, "pageToken=p2") {
			return pluginapi.HTTPResponse{StatusCode: http.StatusOK, Body: []byte(page2)}, nil
		}
		return pluginapi.HTTPResponse{StatusCode: http.StatusOK, Body: []byte(page1)}, nil
	})

	mgr := New(cfg, client)
	if err := mgr.Refresh(context.Background(), "fw_test_12345678"); err != nil {
		t.Fatalf("Refresh error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 paginated calls, got %d", calls)
	}

	models := mgr.Models()
	if len(models) == 0 || models[0].ShortID != "auto" {
		t.Fatalf("expected auto first, got %+v", models)
	}

	for _, want := range []struct {
		lookup string
		wire   string
	}{
		{"fireworks-nexus/auto", "auto"},
		{"auto", "auto"},
		{"fireworks-nexus/glm-5p3", "accounts/fireworks/models/glm-5p3"},
		{"accounts/fireworks/models/glm-5p3", "accounts/fireworks/models/glm-5p3"},
		{"fireworks-nexus/glm-latest", "accounts/fireworks/routers/glm-latest"},
		{"fireworks-nexus/glm-fast-latest", "accounts/fireworks/routers/glm-fast-latest"},
		{"fireworks-nexus/glm-5p3-fast", "accounts/fireworks/routers/glm-5p3-fast"},
		{"fireworks-nexus/deepseek-v4-flash-flex", "accounts/fireworks/routers/deepseek-v4-flash-flex"},
		{"fireworks-nexus/deepseek-v4-flash-ultrafast", "accounts/fireworks/routers/deepseek-v4-flash-ultrafast"},
		{"fireworks-nexus/deepseek-v4-flash:priority", "accounts/fireworks/models/deepseek-v4-flash"},
		{"fireworks-nexus/kimi-latest", "accounts/fireworks/routers/kimi-latest"},
	} {
		rec, ok := mgr.Lookup(want.lookup)
		if !ok {
			t.Fatalf("missing model %q", want.lookup)
		}
		if rec.WireID != want.wire {
			t.Fatalf("model %q wire=%q, want %q", want.lookup, rec.WireID, want.wire)
		}
	}

	pRec, _ := mgr.Lookup("fireworks-nexus/deepseek-v4-flash:priority")
	if pRec.ServiceTier != "priority" {
		t.Fatalf("expected ServiceTier=priority, got %q", pRec.ServiceTier)
	}
	stdRec, _ := mgr.Lookup("accounts/fireworks/models/deepseek-v4-flash")
	if stdRec.ServiceTier != "" {
		t.Fatalf("wire lookup should resolve standard model, got ServiceTier=%q", stdRec.ServiceTier)
	}

	for _, excluded := range []string{"audio-whisper", "spot-only", "deepseek-v4-flash-flex-spot", "auto-instant"} {
		if _, ok := mgr.Lookup(excluded); ok {
			t.Fatalf("expected %q to be excluded", excluded)
		}
	}
}

func TestMalformedCatalogPreservesStaleSnapshot(t *testing.T) {
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	respBody := `{"data":[{"name":"accounts/fireworks/models/glm-5p3","use_cases":["coding"]}]}`
	mgr := New(cfg, fakeClient(func(_ context.Context, _ pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{StatusCode: http.StatusOK, Body: []byte(respBody)}, nil
	}))
	if err := mgr.Refresh(context.Background(), "fw_test_12345678"); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Lookup("glm-5p3"); !ok {
		t.Fatal("expected glm-5p3")
	}

	// Malformed 200 {} without "data" must not wipe the working catalog.
	respBody = `{}`
	if err := mgr.Refresh(context.Background(), "fw_test_12345678"); err == nil {
		t.Fatal("expected error for missing data field")
	}
	if _, ok := mgr.Lookup("glm-5p3"); !ok {
		t.Fatal("expected stale snapshot to survive malformed 200")
	}
}
