package plugin

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func decodeEnv(t *testing.T, raw []byte) pluginabi.Envelope {
	t.Helper()
	var env pluginabi.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	return env
}

func TestKeylessRegisterAndSettingsPage(t *testing.T) {
	bridge := NewHostBridge(func(method string, _ []byte) ([]byte, error) {
		if method == pluginabi.MethodHostAuthList {
			return okEnvelope(hostAuthListResponse{}), nil
		}
		return okEnvelope(struct{}{}), nil
	})
	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: []byte("")})
	raw, err := mgr.HandleCall(pluginabi.MethodPluginRegister, regReq)
	if err != nil {
		t.Fatal(err)
	}
	env := decodeEnv(t, raw)
	if !env.OK {
		t.Fatalf("expected keyless register OK, got %+v", env.Error)
	}

	// No models published while idle.
	mRaw, _ := mgr.HandleCall(pluginabi.MethodModelStatic, nil)
	var mResp pluginapi.ModelResponse
	_ = json.Unmarshal(decodeEnv(t, mRaw).Result, &mResp)
	if len(mResp.Models) != 0 {
		t.Fatalf("expected 0 models while idle, got %d", len(mResp.Models))
	}

	// Settings page renders cleanly without embedding config values.
	pageReq, _ := json.Marshal(managementCallRequest{
		ManagementRequest: pluginapi.ManagementRequest{Method: "GET", Path: "/v0/resource/plugins/fireworks-nexus-cpa/settings"},
	})
	pRaw, _ := mgr.HandleCall(pluginabi.MethodManagementHandle, pageReq)
	var pResp pluginapi.ManagementResponse
	_ = json.Unmarshal(decodeEnv(t, pRaw).Result, &pResp)
	if pResp.StatusCode != 200 || !strings.Contains(string(pResp.Body), "Fireworks Nexus") {
		t.Fatalf("unexpected settings page status=%d", pResp.StatusCode)
	}
}

func TestEndToEndExecuteNonStreamAndStream(t *testing.T) {
	var (
		mu          sync.Mutex
		savedAuths  []pluginapi.HostAuthSaveRequest
		emitted     [][]byte
		streamDone  = make(chan struct{})
		lastPostURL string
		lastBody    string
		lastHeaders http.Header
	)
	chunks := [][]byte{
		[]byte("data: {\"id\":\"c1\",\"model\":\"accounts/fireworks/routers/glm-latest\",\"choices\":[{\"delta\":{\"content\":\"pong\"}}]}\n\n"),
		[]byte("data: [DONE]\n\n"),
	}
	chunkIdx := 0

	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		switch method {
		case pluginabi.MethodHostAuthList:
			return okEnvelope(hostAuthListResponse{}), nil
		case pluginabi.MethodHostAuthSave:
			var req pluginapi.HostAuthSaveRequest
			_ = json.Unmarshal(payload, &req)
			mu.Lock()
			savedAuths = append(savedAuths, req)
			mu.Unlock()
			return okEnvelope(struct{}{}), nil
		case pluginabi.MethodHostHTTPDo:
			var req hostHTTPReq
			_ = json.Unmarshal(payload, &req)
			if req.Method == http.MethodGet && strings.Contains(req.URL, "/v1/serverless/models") {
				return okEnvelope(pluginapi.HTTPResponse{
					StatusCode: http.StatusOK,
					Body: []byte(`{"data":[{
						"name":"accounts/fireworks/models/glm-5p3",
						"serverless_mode":"standard",
						"use_cases":["coding"],
						"aliases":["accounts/fireworks/routers/glm-latest"]
					}]}`),
				}), nil
			}
			mu.Lock()
			lastPostURL = req.URL
			lastBody = string(req.Body)
			lastHeaders = req.Headers
			mu.Unlock()
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Headers:    http.Header{"X-Firerouter-Served-Model": {"glm-5p3"}},
				Body:       []byte(`{"id":"msg_1","model":"accounts/fireworks/routers/glm-latest","content":[{"type":"text","text":"pong"}]}`),
			}), nil
		case pluginabi.MethodHostHTTPDoStream:
			var req hostHTTPReq
			_ = json.Unmarshal(payload, &req)
			mu.Lock()
			lastPostURL = req.URL
			lastBody = string(req.Body)
			mu.Unlock()
			return okEnvelope(hostStreamStartResp{StatusCode: http.StatusOK, StreamID: "up-1"}), nil
		case pluginabi.MethodHostHTTPStreamRead:
			if chunkIdx < len(chunks) {
				c := chunks[chunkIdx]
				chunkIdx++
				return okEnvelope(hostStreamReadResp{Payload: c}), nil
			}
			return okEnvelope(hostStreamReadResp{Done: true}), nil
		case pluginabi.MethodHostStreamEmit:
			var req struct {
				Payload []byte `json:"payload"`
			}
			_ = json.Unmarshal(payload, &req)
			mu.Lock()
			emitted = append(emitted, req.Payload)
			mu.Unlock()
			return okEnvelope(struct{}{}), nil
		case pluginabi.MethodHostStreamClose:
			select {
			case <-streamDone:
			default:
				close(streamDone)
			}
			return okEnvelope(struct{}{}), nil
		default:
			return okEnvelope(struct{}{}), nil
		}
	})

	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	cfgYAML := []byte("api-keys:\n  - name: Personal\n    value: fw_test_key_99999999\n")
	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: cfgYAML})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodPluginRegister, regReq)); !env.OK {
		t.Fatalf("register failed: %+v", env.Error)
	}
	if len(savedAuths) != 1 || savedAuths[0].Name != "Personal.json" {
		t.Fatalf("unexpected saved auths: %+v", savedAuths)
	}

	// Non-stream Claude Messages request.
	execReq, _ := json.Marshal(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:           "fireworks-nexus/glm-latest",
			SourceFormat:    "claude",
			OriginalRequest: []byte(`{"model":"fireworks-nexus/glm-latest","max_tokens":64,"messages":[{"role":"user","content":"ping"}]}`),
			AuthProvider:    ProviderID,
			AuthAttributes:  map[string]string{"api_key": "fw_test_key_99999999"},
		},
	})
	eEnv := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodExecutorExecute, execReq))
	if !eEnv.OK {
		t.Fatalf("execute failed: %+v", eEnv.Error)
	}
	var eResp pluginapi.ExecutorResponse
	_ = json.Unmarshal(eEnv.Result, &eResp)
	if lastPostURL != "https://api.fireworks.ai/inference/v1/messages" {
		t.Fatalf("unexpected upstream URL: %s", lastPostURL)
	}
	if !strings.Contains(lastBody, `"model":"accounts/fireworks/routers/glm-latest"`) {
		t.Fatalf("expected wire model in request body, got %s", lastBody)
	}
	if lastHeaders.Get("anthropic-version") != "2023-06-01" {
		t.Fatalf("expected default anthropic-version header, got %v", lastHeaders)
	}
	if !strings.Contains(string(eResp.Payload), `"model":"fireworks-nexus/glm-latest"`) {
		t.Fatalf("expected prefixed response model, got %s", string(eResp.Payload))
	}

	// Streaming OpenAI Chat Completions request.
	streamReq, _ := json.Marshal(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:           "fireworks-nexus/glm-latest",
			SourceFormat:    "openai",
			Stream:          true,
			OriginalRequest: []byte(`{"model":"fireworks-nexus/glm-latest","stream":true,"messages":[{"role":"user","content":"ping"}]}`),
			AuthProvider:    ProviderID,
			AuthAttributes:  map[string]string{"api_key": "fw_test_key_99999999"},
		},
		StreamID: "down-1",
	})
	sEnv := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodExecutorExecuteStream, streamReq))
	if !sEnv.OK {
		t.Fatalf("stream failed: %+v", sEnv.Error)
	}
	select {
	case <-streamDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stream close")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(emitted) != 1 || !strings.Contains(string(emitted[0]), `"model":"fireworks-nexus/glm-latest"`) {
		t.Fatalf("unexpected emitted chunks: %q", emitted)
	}
}

func TestWhitelistHidesModelFromCatalogAndExecutor(t *testing.T) {
	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		switch method {
		case pluginabi.MethodHostAuthList:
			return okEnvelope(hostAuthListResponse{}), nil
		case pluginabi.MethodHostHTTPDo:
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body: []byte(`{"data":[
					{"name":"accounts/fireworks/models/glm-5p3","use_cases":["coding"]},
					{"name":"accounts/fireworks/models/kimi-k3","use_cases":["coding"]}
				]}`),
			}), nil
		default:
			return okEnvelope(struct{}{}), nil
		}
	})
	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	cfgYAML := []byte("api-keys:\n  - fw_wl_key_12345678\nmodels-whitelist:\n  - auto\n  - glm-5p3\n")
	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: cfgYAML})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodPluginRegister, regReq)); !env.OK {
		t.Fatalf("register failed: %+v", env.Error)
	}

	mRaw := mustCall(t, mgr, pluginabi.MethodModelStatic, nil)
	var mResp pluginapi.ModelResponse
	_ = json.Unmarshal(decodeEnv(t, mRaw).Result, &mResp)
	if len(mResp.Models) != 2 {
		t.Fatalf("expected 2 whitelisted models, got %+v", mResp.Models)
	}

	execReq, _ := json.Marshal(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:           "fireworks-nexus/kimi-k3",
			SourceFormat:    "openai",
			OriginalRequest: []byte(`{"model":"fireworks-nexus/kimi-k3","messages":[]}`),
			AuthProvider:    ProviderID,
			AuthAttributes:  map[string]string{"api_key": "fw_wl_key_12345678"},
		},
	})
	env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodExecutorExecute, execReq))
	if env.OK || env.Error == nil || env.Error.HTTPStatus != 404 {
		t.Fatalf("expected 404 for non-whitelisted model, got %+v", env)
	}
}

func TestAuthReconcileRemovesUnconfiguredCredential(t *testing.T) {
	dir := t.TempDir()
	oldKey := "fw_old_key_11111111"
	oldID := authRecordID(oldKey)
	oldFile := filepath.Join(dir, "Old.json")
	oldJSON, _ := json.Marshal(map[string]any{
		"type":    ProviderID,
		"id":      oldID,
		"label":   "Old",
		"api_key": oldKey,
	})
	if err := writeTestFile(oldFile, oldJSON); err != nil {
		t.Fatal(err)
	}

	var disabledSaved bool
	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		switch method {
		case pluginabi.MethodHostAuthList:
			return okEnvelope(hostAuthListResponse{
				Files: []pluginapi.HostAuthFileEntry{{
					ID:        oldID,
					Provider:  ProviderID,
					Type:      ProviderID,
					Name:      "Old.json",
					Path:      oldFile,
					AuthIndex: "idx-1",
				}},
			}), nil
		case pluginabi.MethodHostAuthGet:
			return okEnvelope(pluginapi.HostAuthGetResponse{
				AuthIndex: "idx-1",
				Name:      "Old.json",
				Path:      oldFile,
				JSON:      oldJSON,
			}), nil
		case pluginabi.MethodHostAuthSave:
			var req pluginapi.HostAuthSaveRequest
			_ = json.Unmarshal(payload, &req)
			if strings.Contains(string(req.JSON), `"disabled":true`) {
				disabledSaved = true
				_ = writeTestFile(oldFile, req.JSON)
			}
			return okEnvelope(struct{}{}), nil
		default:
			return okEnvelope(struct{}{}), nil
		}
	})

	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	// Reconfigure with empty api-keys -> managed credential must be disabled & unlinked.
	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: []byte("api-keys: []\n")})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodPluginRegister, regReq)); !env.OK {
		t.Fatalf("register failed: %+v", env.Error)
	}
	if !disabledSaved {
		t.Fatal("expected credential to be saved as disabled before removal")
	}
	if fileExists(oldFile) {
		t.Fatal("expected unconfigured credential file to be removed")
	}
}

func TestPrioritySuffixInjectsServiceTierAndRewritesModel(t *testing.T) {
	var sentBody string
	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		switch method {
		case pluginabi.MethodHostAuthList:
			return okEnvelope(hostAuthListResponse{}), nil
		case pluginabi.MethodHostHTTPDo:
			var req hostHTTPReq
			_ = json.Unmarshal(payload, &req)
			if req.Method == http.MethodGet {
				return okEnvelope(pluginapi.HTTPResponse{
					StatusCode: http.StatusOK,
					Body: []byte(`{"data":[
						{"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","serverless_mode":"standard","use_cases":["coding"]},
						{"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","serverless_mode":"priority"},
						{"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","serverless_mode":"flex","usage_identifier":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-flex"}
					]}`),
				}), nil
			}
			sentBody = string(req.Body)
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"id":"1","model":"deepseek-v4p1-flash-1214","service_tier":"priority","choices":[]}`),
			}), nil
		default:
			return okEnvelope(struct{}{}), nil
		}
	})
	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: []byte("api-keys:\n  - fw_prio_key_12345678\n")})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodPluginRegister, regReq)); !env.OK {
		t.Fatalf("register failed: %+v", env.Error)
	}

	execReq, _ := json.Marshal(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:           "fireworks-nexus/deepseek-v4p1-flash-1214:priority",
			SourceFormat:    "openai",
			OriginalRequest: []byte(`{"model":"fireworks-nexus/deepseek-v4p1-flash-1214:priority","messages":[{"role":"user","content":"ping"}]}`),
			AuthProvider:    ProviderID,
			AuthAttributes:  map[string]string{"api_key": "fw_prio_key_12345678"},
		},
	})
	env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodExecutorExecute, execReq))
	if !env.OK {
		t.Fatalf("priority execute failed: %+v", env.Error)
	}
	if !strings.Contains(sentBody, `"service_tier":"priority"`) || !strings.Contains(sentBody, `"model":"accounts/fireworks/models/deepseek-v4p1-flash-1214"`) {
		t.Fatalf("unexpected upstream priority body: %s", sentBody)
	}
	var eResp pluginapi.ExecutorResponse
	_ = json.Unmarshal(env.Result, &eResp)
	if !strings.Contains(string(eResp.Payload), `"model":"fireworks-nexus/deepseek-v4p1-flash-1214:priority"`) {
		t.Fatalf("expected response model rewritten to :priority, got %s", string(eResp.Payload))
	}
}

func TestSessionAffinityAutoMapping(t *testing.T) {
	// Explicit X-Session-Affinity is preserved.
	h1 := buildUpstreamHeaders(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			SourceFormat: "claude",
			Headers: http.Header{
				"x-session-affinity":       {"explicit-1"},
				"x-claude-code-session-id": {"cc-2"},
				"anthropic-version":        {"2024-01-01"},
			},
			Metadata: map[string]any{"canonical_session_id": "canon-3"},
		},
	}, "fw_key")
	if got := h1.Get("X-Session-Affinity"); got != "explicit-1" {
		t.Fatalf("explicit X-Session-Affinity = %q, want explicit-1", got)
	}
	if got := h1.Get("anthropic-version"); got != "2024-01-01" {
		t.Fatalf("lowercase anthropic-version not forwarded: %q", got)
	}

	// Lowercase x-claude-code-session-id maps to X-Session-Affinity.
	h2 := buildUpstreamHeaders(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			SourceFormat: "claude",
			Headers:      http.Header{"x-claude-code-session-id": {"cc-session-42"}},
			Metadata:     map[string]any{"canonical_session_id": "canon-3"},
		},
	}, "fw_key")
	if got := h2.Get("X-Session-Affinity"); got != "cc-session-42" {
		t.Fatalf("mapped X-Session-Affinity = %q, want cc-session-42", got)
	}

	// CPA canonical_session_id fallback populates X-Session-Affinity.
	h3 := buildUpstreamHeaders(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			SourceFormat: "openai",
			Metadata:     map[string]any{"canonical_session_id": "canon-99"},
		},
	}, "fw_key")
	if got := h3.Get("X-Session-Affinity"); got != "canon-99" {
		t.Fatalf("canonical fallback X-Session-Affinity = %q, want canon-99", got)
	}
}

func TestPayloadPriorityAndThinkingMetadata(t *testing.T) {
	var sentBody string
	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		switch method {
		case pluginabi.MethodHostAuthList:
			return okEnvelope(hostAuthListResponse{}), nil
		case pluginabi.MethodHostHTTPDo:
			var req hostHTTPReq
			_ = json.Unmarshal(payload, &req)
			if req.Method == http.MethodGet {
				return okEnvelope(pluginapi.HTTPResponse{
					StatusCode: http.StatusOK,
					Body:       []byte(`{"data":[{"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","serverless_mode":"standard","use_cases":["coding"]}]}`),
				}), nil
			}
			sentBody = string(req.Body)
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"id":"1","model":"deepseek-v4p1-flash-1214","choices":[]}`),
			}), nil
		default:
			return okEnvelope(struct{}{}), nil
		}
	})
	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: []byte("api-keys:\n  - fw_think_key_12345678\n")})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodPluginRegister, regReq)); !env.OK {
		t.Fatalf("register failed: %+v", env.Error)
	}

	mRaw := mustCall(t, mgr, pluginabi.MethodModelStatic, nil)
	var mResp pluginapi.ModelResponse
	_ = json.Unmarshal(decodeEnv(t, mRaw).Result, &mResp)
	if len(mResp.Models) == 0 || mResp.Models[0].Thinking == nil || !mResp.Models[0].Thinking.ZeroAllowed || len(mResp.Models[0].Thinking.Levels) == 0 {
		t.Fatalf("expected ThinkingSupport on published models, got %+v", mResp.Models)
	}

	// CPA puts suffix/rule-processed body in Payload; plugin must prefer Payload over OriginalRequest.
	execReq, _ := json.Marshal(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:           "fireworks-nexus/deepseek-v4p1-flash-1214",
			SourceFormat:    "openai",
			Payload:         []byte(`{"model":"fireworks-nexus/deepseek-v4p1-flash-1214","reasoning_effort":"max","messages":[{"role":"user","content":"hi"}]}`),
			OriginalRequest: []byte(`{"model":"fireworks-nexus/deepseek-v4p1-flash-1214(max)","messages":[{"role":"user","content":"hi"}]}`),
			AuthProvider:    ProviderID,
			AuthAttributes:  map[string]string{"api_key": "fw_think_key_12345678"},
		},
	})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodExecutorExecute, execReq)); !env.OK {
		t.Fatalf("execute failed: %+v", env.Error)
	}
	if !strings.Contains(sentBody, `"reasoning_effort":"max"`) {
		t.Fatalf("expected Payload reasoning_effort to be forwarded, got %s", sentBody)
	}
}

func TestUnprefixedResponseModelRestoresWireIDToShortID(t *testing.T) {
	bridge := NewHostBridge(func(method string, payload []byte) ([]byte, error) {
		switch method {
		case pluginabi.MethodHostAuthList:
			return okEnvelope(hostAuthListResponse{}), nil
		case pluginabi.MethodHostHTTPDo:
			var req hostHTTPReq
			_ = json.Unmarshal(payload, &req)
			if req.Method == http.MethodGet {
				return okEnvelope(pluginapi.HTTPResponse{
					StatusCode: http.StatusOK,
					Body: []byte(`{"data":[
						{"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","serverless_mode":"standard","use_cases":["coding"]},
						{"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","serverless_mode":"flex","usage_identifier":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-flex"}
					]}`),
				}), nil
			}
			return okEnvelope(pluginapi.HTTPResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"id":"msg_1","model":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-flex","content":[{"type":"text","text":"pong"}]}`),
			}), nil
		default:
			return okEnvelope(struct{}{}), nil
		}
	})
	mgr := NewManager(bridge)
	defer mgr.HandleCall(pluginabi.MethodPluginShutdown, nil)

	cfgYAML := []byte("api-keys:\n  - fw_unprefixed_12345678\nmodel-prefix:\n  enabled: false\n")
	regReq, _ := json.Marshal(lifecycleRequest{ConfigYAML: cfgYAML})
	if env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodPluginRegister, regReq)); !env.OK {
		t.Fatalf("register failed: %+v", env.Error)
	}

	execReq, _ := json.Marshal(executorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:          "deepseek-v4p1-flash-1214-flex",
			SourceFormat:   "claude",
			Payload:        []byte(`{"model":"deepseek-v4p1-flash-1214-flex","max_tokens":16,"messages":[{"role":"user","content":"ping"}]}`),
			AuthProvider:   ProviderID,
			AuthAttributes: map[string]string{"api_key": "fw_unprefixed_12345678"},
		},
	})
	env := decodeEnv(t, mustCall(t, mgr, pluginabi.MethodExecutorExecute, execReq))
	if !env.OK {
		t.Fatalf("execute failed: %+v", env.Error)
	}
	var eResp pluginapi.ExecutorResponse
	_ = json.Unmarshal(env.Result, &eResp)
	if !strings.Contains(string(eResp.Payload), `"model":"deepseek-v4p1-flash-1214-flex"`) {
		t.Fatalf("expected wire model restored to short id, got %s", string(eResp.Payload))
	}
}

func writeTestFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func mustCall(t *testing.T, mgr *Manager, method string, req []byte) []byte {
	t.Helper()
	out, err := mgr.HandleCall(method, req)
	if err != nil {
		t.Fatalf("%s error: %v", method, err)
	}
	return out
}
