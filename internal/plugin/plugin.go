package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/catalog"
	"fireworks-nexus-cpa/internal/config"
	"fireworks-nexus-cpa/internal/errclass"
)

const (
	ProviderID        = "fireworks-nexus"
	pluginName        = "fireworks-nexus-cpa"
	pluginDisplayName = "Fireworks Nexus"
	pluginAuthor      = "nix18"
	pluginVersion     = "0.1.5"
	githubRepoURL     = "https://github.com/nix18/fireworks-nexus-cpa"
	pluginLogo        = "data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSI1MTIiIGhlaWdodD0iNTEyIiB2aWV3Qm94PSIwIDAgNTEyIDUxMiIgZmlsbD0ibm9uZSI+PHJlY3Qgd2lkdGg9IjUxMiIgaGVpZ2h0PSI1MTIiIHJ4PSI5NiIgZmlsbD0iIzY3MjBGRiIvPjxwYXRoIGQ9Ik0yNTYgOTZMMzA0IDIxMkw0MjAgMjU2TDMwNCAzMDBMMjU2IDQxNkwyMDggMzAwTDkyIDI1NkwyMDggMjEyTDI1NiA5NloiIGZpbGw9IndoaXRlIi8+PC9zdmc+"
)

const registerRefreshTimeout = 10 * time.Second

// Manager owns plugin state and dispatches all CPA v8 RPC methods.
type Manager struct {
	bridge *HostBridge

	lifeMu sync.Mutex

	mu   sync.RWMutex
	cfg  config.Config
	mgr  *catalog.Manager
	stop chan struct{}
	done chan struct{}

	authWatchMu sync.Mutex
	authWatch   *authWatch

	userCacheMu sync.Mutex
	userCache   map[string]cachedUserIdentity
}

func NewManager(bridge *HostBridge) *Manager {
	return &Manager{bridge: bridge}
}

func (m *Manager) HandleCall(method string, request []byte) (resp []byte, err error) {
	debugTrace("handle method=%s request_bytes=%d", method, len(request))
	defer func() {
		if r := recover(); r != nil {
			resp = ErrEnvelope("plugin_error", fmt.Sprintf("internal error handling %s", method))
			err = nil
		}
	}()
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		return m.handleLifecycle(request)
	case pluginabi.MethodModelStatic, pluginabi.MethodModelForAuth:
		return m.handleModels()
	case pluginabi.MethodPluginShutdown:
		return m.handleShutdown()
	case pluginabi.MethodExecutorExecute:
		return m.handleExecute(request)
	case pluginabi.MethodExecutorExecuteStream:
		return m.handleExecuteStream(request)
	case pluginabi.MethodAuthIdentifier:
		return okEnvelope(map[string]string{"identifier": ProviderID}), nil
	case pluginabi.MethodAuthParse:
		var req pluginapi.AuthParseRequest
		if json.Unmarshal(request, &req) != nil {
			return ErrEnvelope("invalid_request", "malformed auth parse request body"), nil
		}
		m.mu.RLock()
		cfg := m.cfg
		m.mu.RUnlock()
		resp, err := (authProvider{cfg: cfg}).ParseAuth(context.Background(), req)
		if err != nil {
			return ErrEnvelope("auth_failure", err.Error()), nil
		}
		return okEnvelope(resp), nil
	case pluginabi.MethodAuthLoginStart:
		var req struct {
			pluginapi.AuthLoginStartRequest
		}
		if json.Unmarshal(request, &req) != nil {
			return ErrEnvelope("invalid_request", "malformed auth login request body"), nil
		}
		_, err := (authProvider{}).StartLogin(context.Background(), req.AuthLoginStartRequest)
		return ErrEnvelope("unsupported", err.Error()), nil
	case pluginabi.MethodAuthLoginPoll:
		var req struct {
			pluginapi.AuthLoginPollRequest
		}
		if json.Unmarshal(request, &req) != nil {
			return ErrEnvelope("invalid_request", "malformed auth poll request body"), nil
		}
		_, err := (authProvider{}).PollLogin(context.Background(), req.AuthLoginPollRequest)
		return ErrEnvelope("unsupported", err.Error()), nil
	case pluginabi.MethodAuthRefresh:
		var req struct {
			pluginapi.AuthRefreshRequest
		}
		if json.Unmarshal(request, &req) != nil {
			return ErrEnvelope("invalid_request", "malformed auth refresh request body"), nil
		}
		resp, err := (authProvider{}).RefreshAuth(context.Background(), req.AuthRefreshRequest)
		if err != nil {
			return ErrEnvelope("auth_failure", err.Error()), nil
		}
		return okEnvelope(resp), nil
	case pluginabi.MethodQuotaIdentifier:
		return okEnvelope(map[string]string{"identifier": ProviderID}), nil
	case pluginabi.MethodQuotaDescribe:
		return okEnvelope(pluginapi.QuotaDescribeResponse{
			SupportedProviders: []string{ProviderID},
			DisplayName:        pluginDisplayName,
		}), nil
	case pluginabi.MethodQuotaFetch:
		var req pluginapi.QuotaFetchRequest
		if json.Unmarshal(request, &req) != nil {
			return ErrEnvelope("invalid_request", "malformed quota request"), nil
		}
		result, err := m.FetchQuota(context.Background(), req)
		if err != nil {
			return ErrEnvelope("quota_failure", err.Error()), nil
		}
		return okEnvelope(result), nil
	case pluginabi.MethodQuotaReset:
		return ErrEnvelope("unsupported", "Fireworks Nexus does not support manual quota resets"), nil
	case pluginabi.MethodExecutorIdentifier:
		return okEnvelope(map[string]string{"identifier": ProviderID}), nil
	case pluginabi.MethodExecutorCountTokens:
		return classEnvelope(&errclass.Error{
			Class:   errclass.ClassUnsupported,
			Message: "executor.count_tokens is not supported by fireworks-nexus",
		}), nil
	case pluginabi.MethodExecutorHTTPRequest:
		return classEnvelope(&errclass.Error{
			Class:   errclass.ClassUnsupported,
			Message: "executor.http_request is not supported by fireworks-nexus",
		}), nil
	case pluginabi.MethodManagementRegister:
		return m.handleManagementRegister(request)
	case pluginabi.MethodManagementHandle:
		return m.handleManagementRequest(request)
	default:
		return ErrEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type capabilities struct {
	ModelProvider         bool                         `json:"model_provider"`
	AuthProvider          bool                         `json:"auth_provider"`
	Executor              bool                         `json:"executor"`
	ExecutorModelScope    pluginapi.ExecutorModelScope `json:"executor_model_scope,omitempty"`
	ExecutorInputFormats  []string                     `json:"executor_input_formats,omitempty"`
	ExecutorOutputFormats []string                     `json:"executor_output_formats,omitempty"`
	QuotaProvider         bool                         `json:"quota_provider"`
	ManagementAPI         bool                         `json:"management_api"`
}

type registrationResult struct {
	SchemaVersion uint32             `json:"schema_version"`
	Metadata      pluginapi.Metadata `json:"metadata"`
	Capabilities  capabilities       `json:"capabilities"`
}

func registrationEnvelope() []byte {
	formats := []string{"openai", "claude", "openai-response"}
	return okEnvelope(registrationResult{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             pluginDisplayName,
			Logo:             pluginLogo,
			Version:          pluginVersion,
			Author:           pluginAuthor,
			GitHubRepository: githubRepoURL,
		},
		Capabilities: capabilities{
			ModelProvider:         true,
			AuthProvider:          true,
			Executor:              true,
			ExecutorModelScope:    pluginapi.ExecutorModelScopeOAuth,
			ExecutorInputFormats:  formats,
			ExecutorOutputFormats: formats,
			QuotaProvider:         true,
			ManagementAPI:         true,
		},
	})
}

var errNoAPIKey = fmt.Errorf("no api key configured")

func (m *Manager) handleLifecycle(request []byte) ([]byte, error) {
	var req lifecycleRequest
	if err := json.Unmarshal(request, &req); err != nil {
		return ErrEnvelope("invalid_request", "malformed lifecycle request body"), nil
	}
	cfg, err := config.Load(req.ConfigYAML)
	if err != nil {
		return ErrEnvelope("invalid_config", err.Error()), nil
	}
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), registerRefreshTimeout)
	defer cancel()
	if err := m.reconcileAuthRecords(ctx, cfg); err != nil {
		return ErrEnvelope("auth_reconcile_failed", err.Error()), nil
	}

	var client catalog.HostClient
	if m.bridge != nil {
		client = m.bridge
	}
	mgr := catalog.New(cfg, client)
	var refreshErr error
	if cfg.Configured() {
		refreshErr = refreshOnce(context.Background(), mgr, m.bridge, registerRefreshTimeout, cfg)
	} else {
		refreshErr = errNoAPIKey
		if m.bridge != nil {
			_ = m.bridge.Log("warn", "fireworks-nexus: no API key configured; plugin is idle until a key is added on the Fireworks Nexus settings page", nil)
		}
	}

	if oldDone := m.closeStop(); oldDone != nil {
		<-oldDone
	}

	m.mu.Lock()
	m.cfg = cfg
	if refreshErr != nil && cfg.Configured() && cfg.Catalog.StaleWhileUnavailable {
		if m.mgr != nil && len(m.mgr.Models()) > 0 {
			mgr.SeedFrom(m.mgr)
		} else {
			mgr.SeedAuto()
		}
	}
	m.mgr = mgr
	stop, done := make(chan struct{}), make(chan struct{})
	m.stop, m.done = stop, done
	interval := cfg.Catalog.RefreshInterval
	m.mu.Unlock()

	m.startRefreshLoop(cfg, mgr, interval, stop, done)
	watchCtx, cancelWatch := context.WithTimeout(context.Background(), registerRefreshTimeout)
	m.syncAuthWatch(watchCtx, cfg)
	cancelWatch()
	return registrationEnvelope(), nil
}

func (m *Manager) handleModels() ([]byte, error) {
	m.mu.RLock()
	mgr, cfg := m.mgr, m.cfg
	m.mu.RUnlock()
	models := make([]pluginapi.ModelInfo, 0)
	if mgr != nil {
		for _, rec := range mgr.Models() {
			if !cfg.ModelAllowed(rec.ShortID, rec.WireID) {
				continue
			}
			models = append(models, pluginapi.ModelInfo{
				ID:                        rec.PublicID,
				Object:                    "model",
				OwnedBy:                   ProviderID,
				DisplayName:               rec.DisplayName,
				ContextLength:             rec.ContextLimit,
				MaxCompletionTokens:       rec.OutputLimit,
				SupportedInputModalities:  rec.InputModes,
				SupportedOutputModalities: rec.OutputModes,
				Thinking:                  defaultFireworksThinking(),
			})
		}
	}
	return okEnvelope(pluginapi.ModelResponse{Provider: ProviderID, Models: models}), nil
}

func defaultFireworksThinking() *pluginapi.ThinkingSupport {
	return &pluginapi.ThinkingSupport{
		Min:            1024,
		Max:            131072,
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"none", "low", "medium", "high", "xhigh", "max"},
	}
}

var shutdownDrainTimeout = 15 * time.Second

func (m *Manager) handleShutdown() ([]byte, error) {
	m.lifeMu.Lock()
	defer m.lifeMu.Unlock()
	m.stopAuthWatch()
	if oldDone := m.closeStop(); oldDone != nil {
		<-oldDone
	}
	if m.bridge != nil && !m.bridge.WaitForInFlight(shutdownDrainTimeout) {
		_ = m.bridge.Log("warn", "shutdown proceeding with host callbacks still in flight", nil)
	}
	m.mu.Lock()
	m.cfg, m.mgr = config.Config{}, nil
	m.mu.Unlock()
	return okEnvelope(struct{}{}), nil
}

func (m *Manager) startRefreshLoop(cfg config.Config, mgr *catalog.Manager, interval time.Duration, stop, done chan struct{}) {
	stopCtx, cancel := context.WithCancel(context.Background())
	go func() {
		<-stop
		cancel()
	}()
	go func() {
		ticker := time.NewTicker(interval)
		defer close(done)
		defer ticker.Stop()
		defer cancel()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				func() {
					defer func() {
						if r := recover(); r != nil && m.bridge != nil {
							_ = m.bridge.Log("error", "catalog refresh panicked", nil)
						}
					}()
					_ = refreshOnce(stopCtx, mgr, m.bridge, cfg.RequestTimeout, cfg)
				}()
			}
		}
	}()
}

func (m *Manager) closeStop() chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop == nil {
		return nil
	}
	done := m.done
	close(m.stop)
	m.stop, m.done = nil, nil
	return done
}

func refreshOnce(parent context.Context, mgr *catalog.Manager, bridge *HostBridge, timeout time.Duration, cfg config.Config) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if !cfg.Configured() {
		return errNoAPIKey
	}
	err := mgr.Refresh(ctx, cfg.APIKeys[0].Value)
	if err != nil {
		if bridge != nil {
			_ = bridge.Log("warn", "fireworks-nexus catalog refresh failed", map[string]any{"error": err.Error()})
		}
		return err
	}
	if warnings := mgr.Warnings(); len(warnings) > 0 && bridge != nil {
		_ = bridge.Log("warn", "fireworks-nexus catalog warnings", map[string]any{"warnings": strings.Join(warnings, "; ")})
	}
	return nil
}

func okEnvelope(result any) []byte {
	raw, _ := json.Marshal(result)
	out, _ := json.Marshal(pluginabi.Envelope{OK: true, Result: raw})
	return out
}

func ErrEnvelope(code, message string) []byte {
	out, _ := json.Marshal(pluginabi.Envelope{OK: false, Error: &pluginabi.Error{Code: code, Message: message}})
	return out
}

func availableAuthName(label string, existing map[string]struct{}) string {
	base := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, label)
	base = strings.Trim(base, "-")
	if base == "" {
		base = DefaultCredentialName
	}
	runes := []rune(base)
	if len(runes) > 80 {
		base = string(runes[:80])
	}
	name := base + ".json"
	for n := 2; ; n++ {
		if !authNameTaken(existing, name) {
			return name
		}
		name = fmt.Sprintf("%s-%d.json", base, n)
	}
}

func authNameTaken(existing map[string]struct{}, name string) bool {
	if _, ok := existing[name]; ok {
		return true
	}
	_, ok := existing[strings.ToLower(name)]
	return ok
}
