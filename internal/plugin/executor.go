package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/catalog"
	"fireworks-nexus-cpa/internal/config"
	"fireworks-nexus-cpa/internal/errclass"
	"fireworks-nexus-cpa/internal/wire"
)

type executorRequest struct {
	pluginapi.ExecutorRequest
	StreamID       string `json:"stream_id,omitempty"`
	HostCallbackID string `json:"host_callback_id,omitempty"`
}

type resolvedExecution struct {
	cfg      config.Config
	rec      catalog.ModelRecord
	key      string
	endpoint string
	model    *wire.ModelRewriter
}

func (m *Manager) resolveExecution(req executorRequest) (*resolvedExecution, []byte) {
	m.mu.RLock()
	cfg, mgr := m.cfg, m.mgr
	m.mu.RUnlock()

	if req.AuthProvider != ProviderID {
		return nil, classEnvelope(&errclass.Error{Class: errclass.ClassAuth, Message: "selected auth provider is not fireworks-nexus"})
	}
	key := strings.TrimSpace(req.AuthAttributes["api_key"])
	if key == "" {
		return nil, classEnvelope(&errclass.Error{Class: errclass.ClassAuth, Message: "selected auth has no api key"})
	}
	if !cfg.ProtocolEnabled(req.SourceFormat) {
		return nil, classEnvelope(&errclass.Error{
			Class:      errclass.ClassUnsupported,
			Message:    fmt.Sprintf("protocol %q is disabled or unsupported", req.SourceFormat),
			StatusCode: http.StatusBadRequest,
		})
	}
	endpoint, ok := config.EndpointURL(cfg.BaseURL, req.SourceFormat)
	if !ok {
		return nil, classEnvelope(&errclass.Error{
			Class:      errclass.ClassUnsupported,
			Message:    fmt.Sprintf("unsupported source format %q", req.SourceFormat),
			StatusCode: http.StatusBadRequest,
		})
	}

	var rec catalog.ModelRecord
	var found bool
	if mgr != nil && req.Model != "" {
		rec, found = mgr.Lookup(req.Model)
	}
	if !found || !cfg.ModelAllowed(rec.ShortID, rec.WireID) {
		return nil, classEnvelope(&errclass.Error{
			Class:      errclass.ClassInvalidModel,
			Message:    "model not in routable catalog",
			StatusCode: http.StatusNotFound,
		})
	}

	var rewriter *wire.ModelRewriter
	if cfg.ModelPrefix.ApplyToResponse && req.Model == rec.PublicID {
		baseShort := strings.TrimSuffix(rec.ShortID, catalog.PrioritySuffix)
		rewriter = wire.NewModelRewriter(rec.PublicID, rec.WireID, rec.ShortID, baseShort)
	}
	return &resolvedExecution{
		cfg:      cfg,
		rec:      rec,
		key:      key,
		endpoint: endpoint,
		model:    rewriter,
	}, nil
}

func requestBody(req executorRequest) []byte {
	if len(req.Payload) > 0 {
		return req.Payload
	}
	return req.OriginalRequest
}

func (m *Manager) handleExecute(request []byte) ([]byte, error) {
	var req executorRequest
	if err := json.Unmarshal(request, &req); err != nil {
		return ErrEnvelope("invalid_request", "malformed executor request body"), nil
	}
	if req.Stream {
		return m.executeStream(req)
	}
	res, failEnv := m.resolveExecution(req)
	if res == nil {
		return failEnv, nil
	}
	upstreamBody, eErr := wire.PrepareRequest(res.rec.WireID, res.rec.ServiceTier, requestBody(req), req.SourceFormat)
	if eErr != nil {
		return classEnvelope(eErr), nil
	}
	ctx, cancel := context.WithTimeout(withHostCallbackID(context.Background(), req.HostCallbackID), res.cfg.RequestTimeout)
	defer cancel()
	resp, err := m.bridge.Do(ctx, pluginapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     res.endpoint,
		Headers: buildUpstreamHeaders(req, res.key),
		Body:    upstreamBody,
	})
	if err != nil {
		return classEnvelope(errclass.FromNetwork(err)), nil
	}
	if resp.StatusCode >= 400 {
		return classEnvelope(wire.UpstreamStatusError(resp.StatusCode, resp.Body)), nil
	}
	if int64(len(resp.Body)) > res.cfg.MaxResponseBytes {
		return classEnvelope(errclass.Translation("response exceeds max-response-bytes")), nil
	}
	payload := res.model.Apply(resp.Body)
	return okEnvelope(pluginapi.ExecutorResponse{Payload: payload, Headers: resp.Headers}), nil
}

func (m *Manager) handleExecuteStream(request []byte) ([]byte, error) {
	var req executorRequest
	if err := json.Unmarshal(request, &req); err != nil {
		return ErrEnvelope("invalid_request", "malformed executor request body"), nil
	}
	return m.executeStream(req)
}

func (m *Manager) executeStream(req executorRequest) ([]byte, error) {
	res, failEnv := m.resolveExecution(req)
	if res == nil {
		return failEnv, nil
	}
	upstreamBody, eErr := wire.PrepareRequest(res.rec.WireID, res.rec.ServiceTier, requestBody(req), req.SourceFormat)
	if eErr != nil {
		return classEnvelope(eErr), nil
	}
	ctx, cancel := context.WithTimeout(withHostCallbackID(context.Background(), req.HostCallbackID), res.cfg.RequestTimeout)
	defer cancel()
	st, _, upstreamID, err := m.bridge.DoStream(ctx, pluginapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     res.endpoint,
		Headers: buildUpstreamHeaders(req, res.key),
		Body:    upstreamBody,
	})
	if err != nil {
		return classEnvelope(errclass.FromNetwork(err)), nil
	}
	if st >= 400 {
		var body []byte
		if upstreamID != "" {
			watchdog := time.AfterFunc(res.cfg.RequestTimeout, func() {
				_ = m.bridge.StreamClose(upstreamID)
			})
			body, _, _, _ = m.bridge.StreamRead(upstreamID)
			watchdog.Stop()
			_ = m.bridge.StreamClose(upstreamID)
		}
		return classEnvelope(wire.UpstreamStatusError(st, body)), nil
	}

	downID := req.StreamID
	if m.bridge != nil {
		m.bridge.inFlight.Add(1)
	}
	go func() {
		if m.bridge != nil {
			defer m.bridge.inFlight.Done()
		}
		m.pumpStream(downID, upstreamID, res, req.SourceFormat)
	}()
	return okEnvelope(struct{}{}), nil
}

func (m *Manager) pumpStream(downID, upstreamID string, res *resolvedExecution, sourceFormat string) {
	var closeOnce sync.Once
	closeStreams := func(downErrMsg string) {
		closeOnce.Do(func() {
			_ = m.bridge.StreamClose(upstreamID)
			_ = m.bridge.StreamCloseDownstream(downID, downErrMsg)
		})
	}
	defer closeStreams("")

	var abortReason atomic.Value
	abort := func(reason string) func() {
		return func() {
			defer func() {
				if r := recover(); r != nil && m.bridge != nil {
					_ = m.bridge.Log("error", "stream watchdog panicked", nil)
				}
			}()
			if abortReason.CompareAndSwap(nil, reason) {
				_ = m.bridge.StreamClose(upstreamID)
			}
		}
	}
	idle := time.AfterFunc(res.cfg.StreamIdleTimeout, abort("stream exceeded stream-idle-timeout"))
	defer idle.Stop()
	ceiling := time.AfterFunc(res.cfg.MaxStreamDuration, abort("stream exceeded max-stream-duration"))
	defer ceiling.Stop()

	framer := wire.NewStreamPassthrough(sourceFormat)
	var total int64
	for {
		payload, readErrMsg, closed, err := m.bridge.StreamRead(upstreamID)
		if r, ok := abortReason.Load().(string); ok {
			closeStreams(errclass.Redact(r))
			return
		}
		idle.Reset(res.cfg.StreamIdleTimeout)
		if err != nil {
			closeStreams(errclass.Redact(err.Error()))
			return
		}
		if readErrMsg != "" {
			closeStreams(errclass.Redact(readErrMsg))
			return
		}
		total += int64(len(payload))
		if total > res.cfg.MaxResponseBytes {
			closeStreams("stream exceeded max-response-bytes")
			return
		}
		events, done, convErr := framer.Feed(payload)
		if convErr != nil {
			closeStreams(errclass.Redact(convErr.Message))
			return
		}
		res.model.ApplyAll(events)
		for _, evt := range events {
			if emitErr := m.bridge.StreamEmit(downID, evt); emitErr != nil {
				closeStreams(errclass.Redact(emitErr.Error()))
				return
			}
		}
		if done || closed {
			break
		}
	}
}

func buildUpstreamHeaders(req executorRequest, key string) http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("Authorization", "Bearer "+key)
	if req.SourceFormat == "claude" {
		if v := headerGetFold(req.Headers, "Anthropic-Version"); v != "" {
			h.Set("anthropic-version", v)
		} else {
			h.Set("anthropic-version", "2023-06-01")
		}
		if b := headerGetFold(req.Headers, "Anthropic-Beta"); b != "" {
			h.Set("anthropic-beta", b)
		}
	}
	// Forward session affinity, cache isolation, and optional client-supplied provider keys.
	for _, name := range []string{
		"X-Session-Affinity",
		"X-Multi-Turn-Session-Id",
		"X-Prompt-Cache-Isolation-Key",
		"X-Session-Id",
		"X-Claude-Code-Session-Id",
		"Session-Id",
		"X-Fireworks-Session-Id",
		"X-Anthropic-Api-Key",
		"X-Openai-Api-Key",
	} {
		if v := headerGetFold(req.Headers, name); v != "" {
			h.Set(name, v)
		}
	}
	// Fireworks Serverless uses X-Session-Affinity for replica-sticky KV cache routing.
	if h.Get("X-Session-Affinity") == "" {
		if sid := resolveSessionAffinity(req); sid != "" {
			h.Set("X-Session-Affinity", sid)
		}
	}
	return h
}

func resolveSessionAffinity(req executorRequest) string {
	for _, name := range []string{
		"X-Multi-Turn-Session-Id",
		"X-Claude-Code-Session-Id",
		"X-Session-Id",
		"Session-Id",
		"X-Fireworks-Session-Id",
	} {
		if v := headerGetFold(req.Headers, name); v != "" {
			return v
		}
	}
	if sid, ok := req.Metadata["canonical_session_id"].(string); ok {
		return strings.TrimSpace(sid)
	}
	return ""
}

// headerGetFold reads a header case-insensitively even when req.Headers was
// populated via json.Unmarshal (which preserves non-canonical lowercase keys).
func headerGetFold(h http.Header, name string) string {
	if len(h) == 0 {
		return ""
	}
	if v := strings.TrimSpace(h.Get(name)); v != "" {
		return v
	}
	for k, vals := range h {
		if strings.EqualFold(k, name) {
			for _, v := range vals {
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func classEnvelope(e *errclass.Error) []byte {
	wireErr := errclass.ToEnvelopeError(e)
	out, _ := json.Marshal(pluginabi.Envelope{OK: false, Error: &wireErr})
	return out
}
