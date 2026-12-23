package config

import (
	"testing"
	"time"
)

func TestLoadDefaultsKeyless(t *testing.T) {
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load(nil) error: %v", err)
	}
	if cfg.Configured() {
		t.Fatal("expected Configured() == false with no keys")
	}
	if cfg.BaseURL != DefaultBaseURL {
		t.Fatalf("BaseURL = %q, want %q", cfg.BaseURL, DefaultBaseURL)
	}
	if cfg.CatalogURL != "https://api.fireworks.ai/v1/serverless/models" {
		t.Fatalf("CatalogURL = %q", cfg.CatalogURL)
	}
	if !cfg.ModelPrefix.Enabled || cfg.ModelPrefix.Value != DefaultModelPrefix || !cfg.ModelPrefix.ApplyToResponse {
		t.Fatalf("unexpected ModelPrefix: %+v", cfg.ModelPrefix)
	}
	if !cfg.Catalog.CodingOnly || !cfg.Catalog.StaleWhileUnavailable {
		t.Fatalf("unexpected Catalog defaults: %+v", cfg.Catalog)
	}
	if !cfg.Protocols.ChatCompletions || !cfg.Protocols.Messages || !cfg.Protocols.Responses {
		t.Fatalf("unexpected Protocols defaults: %+v", cfg.Protocols)
	}
}

func TestLoadKeysAndEnvExpansion(t *testing.T) {
	t.Setenv("TEST_NEXUS_KEY", "fw_env_1234567890")
	yamlBody := []byte(`
base-url: "https://us.api.fireworks.ai/inference/v1"
api-keys:
  - value: "fw_direct_11111111"
    name: "Pro-1"
  - "${TEST_NEXUS_KEY}"
  - ""
models-whitelist:
  - "auto"
  - "fireworks-nexus/glm-latest"
catalog:
  refresh-interval: "10m"
  coding-only: false
`)
	cfg, err := Load(yamlBody)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if len(cfg.APIKeys) != 2 {
		t.Fatalf("len(APIKeys) = %d, want 2", len(cfg.APIKeys))
	}
	if cfg.APIKeys[0].Name != "Pro-1" || cfg.APIKeys[1].Value != "fw_env_1234567890" {
		t.Fatalf("unexpected keys: %+v", cfg.APIKeys)
	}
	if GatewayBase(cfg.BaseURL) != "https://us.api.fireworks.ai" {
		t.Fatalf("GatewayBase = %q", GatewayBase(cfg.BaseURL))
	}
	if InferenceBase(cfg.BaseURL) != "https://us.api.fireworks.ai/inference/v1" {
		t.Fatalf("InferenceBase = %q", InferenceBase(cfg.BaseURL))
	}
	if cfg.CatalogURL != "https://us.api.fireworks.ai/v1/serverless/models" {
		t.Fatalf("CatalogURL = %q", cfg.CatalogURL)
	}
	if cfg.Catalog.CodingOnly {
		t.Fatal("expected coding-only false")
	}
	if cfg.Catalog.RefreshInterval != 10*time.Minute {
		t.Fatalf("RefreshInterval = %v", cfg.Catalog.RefreshInterval)
	}
	if !cfg.ModelAllowed("auto", "auto") || !cfg.ModelAllowed("glm-latest", "accounts/fireworks/routers/glm-latest") {
		t.Fatal("expected whitelisted models to be allowed")
	}
	if cfg.ModelAllowed("kimi-latest", "accounts/fireworks/routers/kimi-latest") {
		t.Fatal("expected non-whitelisted model to be rejected")
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"duplicate keys", "api-keys:\n  - fw_dup_12345678\n  - fw_dup_12345678\n"},
		{"empty env var", "api-keys:\n  - ${UNSET_NEXUS_KEY_XYZ}\n"},
		{"http disallowed", "base-url: http://localhost:8080\n"},
		{"short refresh", "catalog:\n  refresh-interval: 30s\n"},
		{"idle exceeds max", "stream-idle-timeout: 10m\nmax-stream-duration: 5m\n"},
		{"bad prefix", "model-prefix:\n  value: -bad\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Load([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestEndpointURLs(t *testing.T) {
	for _, base := range []string{
		"https://api.fireworks.ai",
		"https://api.fireworks.ai/inference",
		"https://api.fireworks.ai/inference/v1",
	} {
		chat, ok := EndpointURL(base, "openai")
		if !ok || chat != "https://api.fireworks.ai/inference/v1/chat/completions" {
			t.Fatalf("base=%s chat=%q ok=%v", base, chat, ok)
		}
		msg, ok := EndpointURL(base, "claude")
		if !ok || msg != "https://api.fireworks.ai/inference/v1/messages" {
			t.Fatalf("base=%s msg=%q ok=%v", base, msg, ok)
		}
		resp, ok := EndpointURL(base, "openai-response")
		if !ok || resp != "https://api.fireworks.ai/inference/v1/responses" {
			t.Fatalf("base=%s resp=%q ok=%v", base, resp, ok)
		}
	}
}
