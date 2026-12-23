// Package plugin implements the CLIProxyAPI v8 RPC dispatcher for the
// Fireworks Nexus provider: lifecycle, catalog refresh, multi-key auth
// reconciliation, native 3-protocol execution, subscription quota reporting,
// and the settings management UI.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// RawCaller performs one CPA host callback round-trip.
type RawCaller func(method string, payload []byte) ([]byte, error)

// HostBridge routes outbound HTTP, auth-store, stream, and log calls through
// CPA's host callbacks while tracking in-flight goroutines for safe shutdown.
type HostBridge struct {
	call     RawCaller
	inFlight sync.WaitGroup

	authSaveMu    sync.Mutex
	authSaves     int
	authSavesIdle chan struct{}
}

func NewHostBridge(call RawCaller) *HostBridge {
	idle := make(chan struct{})
	close(idle)
	return &HostBridge{call: call, authSavesIdle: idle}
}

type hostCallTimeoutError struct{ method string }

func (e *hostCallTimeoutError) Error() string { return "host call " + e.method + " timed out" }

type hostHTTPReq struct {
	HostCallbackID string      `json:"host_callback_id,omitempty"`
	Method         string      `json:"method"`
	URL            string      `json:"url"`
	Headers        http.Header `json:"headers"`
	Body           []byte      `json:"body"`
}

type hostCallbackIDKey struct{}

func withHostCallbackID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, hostCallbackIDKey{}, id)
}

func hostCallbackID(ctx context.Context) string {
	id, _ := ctx.Value(hostCallbackIDKey{}).(string)
	return id
}

type hostAuthListResponse struct {
	Files []pluginapi.HostAuthFileEntry `json:"files"`
}

type hostLogReq struct {
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Fields  map[string]any `json:"fields"`
}

func (b *HostBridge) AuthSave(ctx context.Context, req pluginapi.HostAuthSaveRequest) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("host auth save failed: invalid request")
	}
	b.beginAuthSave()
	var settleOnce sync.Once
	settle := func() { settleOnce.Do(b.endAuthSave) }
	raw, _, callErr := b.callWithTimeoutResult(ctx, pluginabi.MethodHostAuthSave, payload, 0,
		func([]byte) { settle() })
	var timeout *hostCallTimeoutError
	abandoned := errors.As(callErr, &timeout)
	if !abandoned {
		settle()
	}
	if callErr != nil {
		if abandoned {
			return fmt.Errorf("host auth save failed: timed out")
		}
		return fmt.Errorf("host auth save failed")
	}
	env, err := decodeEnvelope(raw)
	if err != nil || !env.OK {
		return fmt.Errorf("host auth save failed")
	}
	return nil
}

func (b *HostBridge) beginAuthSave() {
	b.authSaveMu.Lock()
	if b.authSaves == 0 {
		b.authSavesIdle = make(chan struct{})
	}
	b.authSaves++
	b.authSaveMu.Unlock()
}

func (b *HostBridge) endAuthSave() {
	b.authSaveMu.Lock()
	b.authSaves--
	if b.authSaves == 0 {
		close(b.authSavesIdle)
	}
	b.authSaveMu.Unlock()
}

func (b *HostBridge) WaitAuthSaves(ctx context.Context) error {
	b.authSaveMu.Lock()
	idle := b.authSavesIdle
	b.authSaveMu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("host auth save still in flight: credential state unknown")
	}
}

func (b *HostBridge) AuthList(ctx context.Context) ([]pluginapi.HostAuthFileEntry, error) {
	raw, err := b.callWithTimeout(ctx, pluginabi.MethodHostAuthList, []byte("{}"))
	if err != nil {
		if strings.Contains(err.Error(), "timed out") {
			return nil, fmt.Errorf("host auth list failed: timed out")
		}
		return nil, fmt.Errorf("host auth list failed")
	}
	env, err := decodeEnvelope(raw)
	if err != nil || !env.OK {
		return nil, fmt.Errorf("host auth list failed")
	}
	var resp hostAuthListResponse
	if len(env.Result) > 0 && json.Unmarshal(env.Result, &resp) != nil {
		return nil, fmt.Errorf("host auth list failed: undecodable response body")
	}
	return resp.Files, nil
}

func (b *HostBridge) AuthGet(ctx context.Context, authIndex string) (pluginapi.HostAuthGetResponse, error) {
	payload, err := json.Marshal(pluginapi.HostAuthGetRequest{AuthIndex: authIndex})
	if err != nil {
		return pluginapi.HostAuthGetResponse{}, fmt.Errorf("host auth get failed: invalid request")
	}
	raw, err := b.callWithTimeout(ctx, pluginabi.MethodHostAuthGet, payload)
	if err != nil {
		if strings.Contains(err.Error(), "timed out") {
			return pluginapi.HostAuthGetResponse{}, fmt.Errorf("host auth get failed: timed out")
		}
		return pluginapi.HostAuthGetResponse{}, fmt.Errorf("host auth get failed")
	}
	env, err := decodeEnvelope(raw)
	if err != nil || !env.OK {
		return pluginapi.HostAuthGetResponse{}, fmt.Errorf("host auth get failed")
	}
	var resp pluginapi.HostAuthGetResponse
	if len(env.Result) > 0 && json.Unmarshal(env.Result, &resp) != nil {
		return pluginapi.HostAuthGetResponse{}, fmt.Errorf("host auth get failed: undecodable response body")
	}
	return resp, nil
}

type hostStreamIDReq struct {
	StreamID string `json:"stream_id"`
}

type hostStreamStartResp struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers,omitempty"`
	StreamID   string      `json:"stream_id,omitempty"`
}

type hostStreamReadResp struct {
	Payload []byte `json:"payload,omitempty"`
	Error   string `json:"error,omitempty"`
	Done    bool   `json:"done,omitempty"`
}

func decodeEnvelope(raw []byte) (pluginabi.Envelope, error) {
	var env pluginabi.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return pluginabi.Envelope{}, fmt.Errorf("undecodable host response")
	}
	return env, nil
}

func (b *HostBridge) callWithTimeout(ctx context.Context, method string, payload []byte) ([]byte, error) {
	raw, _, err := b.callWithTimeoutResult(ctx, method, payload, 0, nil)
	return raw, err
}

var streamTimeoutGrace = 3 * time.Second

func (b *HostBridge) callWithTimeoutResult(ctx context.Context, method string, payload []byte, grace time.Duration, abandon func(raw []byte)) ([]byte, bool, error) {
	type callResult struct {
		raw []byte
		err error
	}
	done := make(chan callResult, 1)
	b.inFlight.Add(1)
	var (
		hs      sync.Mutex
		exited  bool
		drained bool
		letGo   bool
	)
	maybeRelease := func() {
		if exited && drained && !letGo {
			letGo = true
			b.inFlight.Done()
		}
	}
	settle := func() {
		hs.Lock()
		drained = true
		maybeRelease()
		hs.Unlock()
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- callResult{err: fmt.Errorf("host callback panicked")}
			}
			hs.Lock()
			exited = true
			maybeRelease()
			hs.Unlock()
		}()
		raw, err := b.call(method, payload)
		done <- callResult{raw: raw, err: err}
	}()
	select {
	case res := <-done:
		settle()
		return res.raw, false, res.err
	case <-ctx.Done():
		if grace > 0 {
			t := time.NewTimer(grace)
			defer t.Stop()
			select {
			case res := <-done:
				settle()
				return res.raw, true, res.err
			case <-t.C:
			}
		}
		if abandon != nil {
			go func() {
				res := <-done
				abandon(res.raw)
				settle()
			}()
			return nil, false, &hostCallTimeoutError{method: method}
		}
		settle()
		return nil, false, &hostCallTimeoutError{method: method}
	}
}

func (b *HostBridge) WaitForInFlight(timeout time.Duration) bool {
	drained := make(chan struct{})
	go func() {
		b.inFlight.Wait()
		close(drained)
	}()
	select {
	case <-drained:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (b *HostBridge) invoke(ctx context.Context, method string, payload any, what string) (pluginabi.Envelope, error) {
	payloadBytes, _ := json.Marshal(payload)
	raw, err := b.callWithTimeout(ctx, method, payloadBytes)
	if err != nil {
		return pluginabi.Envelope{}, fmt.Errorf("%s failed: %w", what, err)
	}
	env, err := decodeEnvelope(raw)
	if err != nil {
		return pluginabi.Envelope{}, fmt.Errorf("%s failed: %w", what, err)
	}
	if !env.OK {
		msg := ""
		if env.Error != nil {
			msg = env.Error.Message
		}
		return pluginabi.Envelope{}, fmt.Errorf("%s failed: %s", what, msg)
	}
	return env, nil
}

func (b *HostBridge) Do(ctx context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	env, err := b.invoke(ctx, pluginabi.MethodHostHTTPDo, hostHTTPReq{
		HostCallbackID: hostCallbackID(ctx),
		Method:         req.Method,
		URL:            req.URL,
		Headers:        req.Headers,
		Body:           req.Body,
	}, "host http do")
	if err != nil {
		return pluginapi.HTTPResponse{}, err
	}
	var resp pluginapi.HTTPResponse
	if len(env.Result) > 0 && json.Unmarshal(env.Result, &resp) != nil {
		return pluginapi.HTTPResponse{}, fmt.Errorf("host http do failed: undecodable response body")
	}
	return resp, nil
}

func (b *HostBridge) DoStream(ctx context.Context, req pluginapi.HTTPRequest) (statusCode int, headers http.Header, upstreamStreamID string, err error) {
	payloadBytes, _ := json.Marshal(hostHTTPReq{
		HostCallbackID: hostCallbackID(ctx),
		Method:         req.Method,
		URL:            req.URL,
		Headers:        req.Headers,
		Body:           req.Body,
	})
	raw, late, err := b.callWithTimeoutResult(ctx, pluginabi.MethodHostHTTPDoStream, payloadBytes, streamTimeoutGrace, b.closeLateStream)
	if late {
		b.closeLateStream(raw)
		return 0, nil, "", fmt.Errorf("host http do_stream failed: host call %s timed out", pluginabi.MethodHostHTTPDoStream)
	}
	if err != nil {
		return 0, nil, "", fmt.Errorf("host http do_stream failed: %w", err)
	}
	env, derr := decodeEnvelope(raw)
	if derr != nil {
		return 0, nil, "", fmt.Errorf("host http do_stream failed: %w", derr)
	}
	if !env.OK {
		msg := ""
		if env.Error != nil {
			msg = env.Error.Message
		}
		return 0, nil, "", fmt.Errorf("host http do_stream failed: %s", msg)
	}
	var out hostStreamStartResp
	if len(env.Result) > 0 && json.Unmarshal(env.Result, &out) != nil {
		return 0, nil, "", fmt.Errorf("host http do_stream failed: undecodable response body")
	}
	return out.StatusCode, out.Headers, out.StreamID, nil
}

func (b *HostBridge) closeLateStream(raw []byte) {
	env, err := decodeEnvelope(raw)
	if err != nil || !env.OK || len(env.Result) == 0 {
		return
	}
	var out hostStreamStartResp
	if json.Unmarshal(env.Result, &out) != nil || out.StreamID == "" {
		return
	}
	_ = b.StreamClose(out.StreamID)
}

func (b *HostBridge) StreamRead(upstreamStreamID string) (payload []byte, errMsg string, done bool, err error) {
	env, err := b.invoke(context.Background(), pluginabi.MethodHostHTTPStreamRead,
		hostStreamIDReq{StreamID: upstreamStreamID}, "host http stream_read")
	if err != nil {
		return nil, "", false, err
	}
	var out hostStreamReadResp
	if len(env.Result) > 0 && json.Unmarshal(env.Result, &out) != nil {
		return nil, "", false, fmt.Errorf("host http stream_read failed: undecodable response body")
	}
	return out.Payload, out.Error, out.Done, nil
}

func (b *HostBridge) StreamClose(upstreamStreamID string) error {
	_, err := b.invoke(context.Background(), pluginabi.MethodHostHTTPStreamClose,
		hostStreamIDReq{StreamID: upstreamStreamID}, "host http stream_close")
	return err
}

var (
	logTimeout  = 5 * time.Second
	emitTimeout = logTimeout
)

func (b *HostBridge) StreamEmit(downstreamStreamID string, payload []byte) error {
	req := struct {
		StreamID string `json:"stream_id"`
		Payload  []byte `json:"payload"`
	}{downstreamStreamID, payload}
	ctx, cancel := context.WithTimeout(context.Background(), emitTimeout)
	defer cancel()
	_, err := b.invoke(ctx, pluginabi.MethodHostStreamEmit, req, "host stream emit")
	return err
}

func (b *HostBridge) StreamCloseDownstream(downstreamStreamID string, errMsg string) error {
	req := struct {
		StreamID string `json:"stream_id"`
		Error    string `json:"error,omitempty"`
	}{downstreamStreamID, errMsg}
	ctx, cancel := context.WithTimeout(context.Background(), emitTimeout)
	defer cancel()
	_, err := b.invoke(ctx, pluginabi.MethodHostStreamClose, req, "host stream close")
	return err
}

func (b *HostBridge) Log(level, message string, fields map[string]any) error {
	ctx, cancel := context.WithTimeout(context.Background(), logTimeout)
	defer cancel()
	_, err := b.invoke(ctx, pluginabi.MethodHostLog,
		hostLogReq{Level: level, Message: message, Fields: fields}, "host log")
	return err
}
