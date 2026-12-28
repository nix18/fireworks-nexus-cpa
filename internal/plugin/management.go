package plugin

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/catalog"
	"fireworks-nexus-cpa/internal/config"
)

const (
	settingsResourcePath = "/settings"
	modelsRoutePath      = "/fireworks-nexus/models"
	settingsMenuLabel    = pluginDisplayName
)

var modelsFetchTimeout = 20 * time.Second

func (m *Manager) handleManagementRegister(request []byte) ([]byte, error) {
	if len(request) > 0 {
		var req pluginapi.ManagementRegistrationRequest
		if err := json.Unmarshal(request, &req); err != nil {
			return ErrEnvelope("invalid_request", "malformed management registration request body"), nil
		}
	}
	routes := []map[string]string{{
		"Method":      "GET",
		"Path":        modelsRoutePath,
		"Description": "Fireworks Nexus model catalog for the settings page",
	}}
	resources := []map[string]string{{
		"Path":        settingsResourcePath,
		"Menu":        settingsMenuLabel,
		"Description": settingsMenuLabel,
	}}
	return okEnvelope(map[string]any{"routes": routes, "resources": resources}), nil
}

type managementCallRequest struct {
	pluginapi.ManagementRequest
	HostCallbackID string `json:"host_callback_id,omitempty"`
}

func (m *Manager) handleManagementRequest(request []byte) ([]byte, error) {
	var req managementCallRequest
	if err := json.Unmarshal(request, &req); err != nil {
		return ErrEnvelope("invalid_request", "malformed management request body"), nil
	}
	switch {
	case strings.HasSuffix(req.Path, modelsRoutePath):
		return okEnvelope(m.modelsResponse()), nil
	case strings.HasSuffix(req.Path, settingsResourcePath):
		return okEnvelope(settingsPage()), nil
	}
	return okEnvelope(pluginapi.ManagementResponse{
		StatusCode: 404,
		Headers:    map[string][]string{"Content-Type": {"text/plain; charset=utf-8"}},
		Body:       []byte("not found"),
	}), nil
}

type catalogModel struct {
	ID       string `json:"id"`
	PublicID string `json:"publicId"`
	WireID   string `json:"wireId"`
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Context  int64  `json:"context"`
}

func (m *Manager) modelsResponse() pluginapi.ManagementResponse {
	m.mu.RLock()
	cfg, snapshot := m.cfg, m.mgr
	m.mu.RUnlock()
	if cfg.CatalogURL == "" {
		if defaults, err := config.Load(nil); err == nil {
			cfg = defaults
		}
	}
	out := struct {
		Models []catalogModel `json:"models"`
		Source string         `json:"source"`
		Error  string         `json:"error,omitempty"`
	}{Models: []catalogModel{}}

	var records []catalog.ModelRecord
	if m.bridge != nil && len(cfg.APIKeys) > 0 {
		live := catalog.New(cfg, m.bridge)
		ctx, cancel := context.WithTimeout(context.Background(), modelsFetchTimeout)
		err := live.Refresh(ctx, cfg.APIKeys[0].Value)
		cancel()
		if err == nil {
			records, out.Source = live.Models(), "live"
		} else {
			out.Error = err.Error()
		}
	}
	if out.Source == "" {
		out.Source = "snapshot"
		if snapshot != nil {
			records = snapshot.Models()
		}
		if len(records) == 0 {
			seed := catalog.New(cfg, nil)
			seed.SeedAuto()
			records = seed.Models()
		}
	}
	for _, rec := range records {
		out.Models = append(out.Models, catalogModel{
			ID:       rec.ShortID,
			PublicID: rec.PublicID,
			WireID:   rec.WireID,
			Name:     rec.DisplayName,
			Mode:     rec.Serverless,
			Context:  rec.ContextLimit,
		})
	}
	body, _ := json.Marshal(out)
	return pluginapi.ManagementResponse{
		StatusCode: 200,
		Headers: map[string][]string{
			"Content-Type":  {"application/json; charset=utf-8"},
			"Cache-Control": {"no-store"},
		},
		Body: body,
	}
}

func settingsPage() pluginapi.ManagementResponse {
	return pluginapi.ManagementResponse{
		StatusCode: 200,
		Headers: map[string][]string{
			"Content-Type":  {"text/html; charset=utf-8"},
			"Cache-Control": {"no-store"},
		},
		Body: []byte(strings.ReplaceAll(settingsPageHTML, "__PLUGIN_ID__", pluginName)),
	}
}

const settingsPageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Fireworks Nexus 设置</title>
<style>
 :root {
  color-scheme: light dark;
  /* Official nexus.fireworks.ai palette (warm charcoal + deep bloom plum + subtle amber) */
  --canvas: #fbfbfb;
  --surface-1: #ffffff;
  --surface-2: #f6f6f6;
  --surface-3: #eeeeee;
  --hairline: #e4e4e4;
  --hairline-strong: #d0d0d0;
  --ink: #1e1d1b;
  --ink-muted: #595959;
  --ink-subtle: #787878;
  --accent: #7a155c;
  --accent-hover: #610a45;
  --accent-soft: rgba(122, 21, 92, .08);
  --accent-border: rgba(122, 21, 92, .26);
  --accent-glow: rgba(122, 21, 92, .05);
  --btn-bg: #1e1d1b;
  --btn-hover: #33312e;
  --btn-fg: #ffffff;
  --amber: #8e3101;
  --amber-soft: #fff7e8;
  --amber-border: #ffdb9f;
  --ok: #15803d;
  --ok-soft: rgba(21, 128, 61, .10);
  --warn: #b45309;
  --warn-soft: rgba(180, 83, 9, .10);
  --danger: #b91c1c;
  --danger-soft: rgba(185, 28, 28, .09);
  --info: #0369a1;
  --info-soft: rgba(3, 105, 161, .10);
  --shadow-sm: 0 1px 2px rgba(30, 29, 27, .04);
  --shadow-lg: 0 16px 44px rgba(30, 29, 27, .12), 0 2px 8px rgba(30, 29, 27, .05);
  --footer-bg: rgba(255, 255, 255, .90);
  --font-ui: "Inter", -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
  --font-mono: "JetBrains Mono", ui-monospace, "SF Mono", Consolas, Menlo, monospace;
 }
 @media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]):not([data-theme="white"]) {
   --canvas: #121110;
   --surface-1: #1a1917;
   --surface-2: #22201e;
   --surface-3: #2a2825;
   --hairline: #302d2a;
   --hairline-strong: #413d39;
   --ink: #f6f5f3;
   --ink-muted: #a8a29e;
   --ink-subtle: #78716c;
   --accent: #c44a9a;
   --accent-hover: #d465ae;
   --accent-soft: rgba(196, 74, 154, .14);
   --accent-border: rgba(196, 74, 154, .34);
   --accent-glow: rgba(122, 21, 92, .22);
   --btn-bg: #f6f5f3;
   --btn-hover: #e5e2dd;
   --btn-fg: #1e1d1b;
   --amber: #ffba50;
   --amber-soft: rgba(249, 141, 0, .14);
   --amber-border: rgba(255, 186, 80, .30);
   --ok: #5db48e;
   --ok-soft: rgba(93, 180, 142, .14);
   --warn: #ffba50;
   --warn-soft: rgba(255, 186, 80, .14);
   --danger: #f87171;
   --danger-soft: rgba(248, 113, 113, .14);
   --info: #38bdf8;
   --info-soft: rgba(56, 189, 248, .14);
   --shadow-sm: 0 1px 0 rgba(255, 255, 255, .03) inset, 0 1px 3px rgba(0, 0, 0, .4);
   --shadow-lg: 0 24px 60px rgba(0, 0, 0, .62), 0 0 0 1px rgba(255, 255, 255, .05) inset;
   --footer-bg: rgba(26, 25, 23, .90);
  }
 }
 :root[data-theme="dark"] {
  color-scheme: dark;
  --canvas: #121110;
  --surface-1: #1a1917;
  --surface-2: #22201e;
  --surface-3: #2a2825;
  --hairline: #302d2a;
  --hairline-strong: #413d39;
  --ink: #f6f5f3;
  --ink-muted: #a8a29e;
  --ink-subtle: #78716c;
  --accent: #c44a9a;
  --accent-hover: #d465ae;
  --accent-soft: rgba(196, 74, 154, .14);
  --accent-border: rgba(196, 74, 154, .34);
  --accent-glow: rgba(122, 21, 92, .22);
  --btn-bg: #f6f5f3;
  --btn-hover: #e5e2dd;
  --btn-fg: #1e1d1b;
  --amber: #ffba50;
  --amber-soft: rgba(249, 141, 0, .14);
  --amber-border: rgba(255, 186, 80, .30);
  --ok: #5db48e;
  --ok-soft: rgba(93, 180, 142, .14);
  --warn: #ffba50;
  --warn-soft: rgba(255, 186, 80, .14);
  --danger: #f87171;
  --danger-soft: rgba(248, 113, 113, .14);
  --info: #38bdf8;
  --info-soft: rgba(56, 189, 248, .14);
  --shadow-sm: 0 1px 0 rgba(255, 255, 255, .03) inset, 0 1px 3px rgba(0, 0, 0, .4);
  --shadow-lg: 0 24px 60px rgba(0, 0, 0, .62), 0 0 0 1px rgba(255, 255, 255, .05) inset;
  --footer-bg: rgba(26, 25, 23, .90);
 }
 :root[data-theme="light"], :root[data-theme="white"] { color-scheme: light; }

 * { box-sizing: border-box; }
 html, body { margin: 0; padding: 0; }
 body {
  background: var(--canvas);
  background-image: radial-gradient(ellipse 72% 320px at 50% -40px, var(--accent-glow), transparent 72%);
  background-repeat: no-repeat;
  color: var(--ink);
  font: 14px/1.55 var(--font-ui);
  -webkit-font-smoothing: antialiased;
  text-rendering: optimizeLegibility;
 }
 ::selection { background: var(--accent-soft); color: var(--ink); }
 ::-webkit-scrollbar { width: 8px; height: 8px; }
 ::-webkit-scrollbar-thumb { background: var(--hairline-strong); border-radius: 4px; }

 .wrap { max-width: 960px; margin: 0 auto; padding: 24px 20px 108px; }

 /* Hero Header */
 .hero {
  display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between;
  gap: 14px 20px; padding: 18px 20px; margin-bottom: 16px;
  border: 1px solid var(--hairline); border-radius: 14px;
  background: linear-gradient(180deg, var(--surface-2) 0%, var(--surface-1) 100%);
  box-shadow: var(--shadow-sm);
 }
 .brand { display: flex; align-items: center; gap: 14px; min-width: 0; }
 .logo {
  width: 40px; height: 40px; border-radius: 10px; flex: 0 0 40px;
  display: grid; place-items: center;
  background: linear-gradient(145deg, #2a2725 0%, #1e1d1b 55%, #350320 100%);
  box-shadow: 0 4px 14px rgba(30, 29, 27, .22), inset 0 1px 0 rgba(255, 255, 255, .14);
 }
 .brand-txt { min-width: 0; }
 .brand-title { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
 h1 { font-size: 18px; font-weight: 650; letter-spacing: -.02em; margin: 0; }
 .brand-sub { color: var(--ink-muted); font-size: 12.5px; margin-top: 2px; }
 .hero-right { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }

 .mono { font-family: var(--font-mono); }
 .pill {
  display: inline-flex; align-items: center; gap: 6px;
  font-size: 12px; font-weight: 500; padding: 3px 10px; border-radius: 999px;
  border: 1px solid var(--hairline-strong); background: var(--surface-2); color: var(--ink-muted);
 }
 .pill.ok { border-color: rgba(89, 212, 153, .32); background: var(--ok-soft); color: var(--ok); }
 .pill.accent { border-color: var(--amber-border); background: var(--amber-soft); color: var(--amber); font-family: var(--font-mono); font-size: 11.5px; }
 .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ink-subtle); }
 .pill.ok .dot { background: var(--ok); box-shadow: 0 0 0 3px var(--ok-soft); }
 .link { background: none; border: none; color: var(--ink-muted); cursor: pointer; padding: 4px 8px; border-radius: 7px; font: inherit; font-size: 12.5px; transition: color .15s, background .15s; }
 .link:hover { color: var(--ink); background: var(--surface-3); }

 /* Overview Metrics Strip */
 .stats { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; margin-bottom: 16px; }
 .stat {
  border: 1px solid var(--hairline); border-radius: 12px; background: var(--surface-1);
  padding: 12px 15px; display: flex; flex-direction: column; gap: 4px;
  transition: border-color .15s;
 }
 .stat:hover { border-color: var(--hairline-strong); }
 .stat-k { font-size: 11.5px; color: var(--ink-subtle); letter-spacing: .01em; display: flex; align-items: center; justify-content: space-between; }
 .stat-v { font-size: 15px; font-weight: 600; color: var(--ink); letter-spacing: -.01em; }
 .stat-s { font-size: 12px; color: var(--ink-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }

 /* Cards / Sections */
 section.card {
  border: 1px solid var(--hairline); border-radius: 14px; background: var(--surface-1);
  padding: 18px 20px; margin: 0 0 14px; box-shadow: var(--shadow-sm);
 }
 .sec-hd { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; margin-bottom: 14px; }
 .sec-title { display: flex; align-items: center; gap: 8px; }
 h2 { font-size: 14.5px; font-weight: 600; letter-spacing: -.01em; margin: 0; }
 .sec-desc { color: var(--ink-muted); font-size: 12.5px; margin: 3px 0 0; }
 .code-tag {
  font-family: var(--font-mono); font-size: 11px; padding: 1px 6px; border-radius: 5px;
  background: var(--surface-2); border: 1px solid var(--hairline); color: var(--ink-muted);
 }

 /* Form Controls */
 .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(250px, 1fr)); gap: 14px 16px; }
 label.f, .f { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: var(--ink-muted); }
 label.f > span.t, .f > span.t { display: flex; align-items: center; gap: 6px; color: var(--ink); font-size: 13px; font-weight: 500; }
 .ctrl-row { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
 .ctrl-row > input { flex: 1 1 200px; min-width: 160px; width: auto; }
 input[type=text], input[type=password] {
  width: 100%; height: 36px; padding: 0 11px;
  border: 1px solid var(--hairline-strong); border-radius: 8px;
  background: var(--surface-2); color: var(--ink); font: inherit; font-size: 13px;
  transition: border-color .15s, box-shadow .15s, background .15s;
 }
 input[type=text]:focus, input[type=password]:focus {
  outline: none; border-color: var(--accent); background: var(--surface-1);
  box-shadow: 0 0 0 3px var(--accent-soft);
 }
 input::placeholder { color: var(--ink-subtle); }

 /* Buttons */
 button.b {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  height: 34px; padding: 0 13px; border-radius: 8px;
  border: 1px solid var(--hairline-strong); background: var(--surface-2); color: var(--ink);
  cursor: pointer; font: inherit; font-size: 13px; font-weight: 500;
  transition: background .15s, border-color .15s, transform .08s, color .15s;
 }
 button.b:hover:not(:disabled) { background: var(--surface-3); border-color: var(--ink-subtle); }
 button.b:active:not(:disabled) { transform: translateY(1px); }
 button.primary {
  background: var(--btn-bg); border-color: var(--btn-bg); color: var(--btn-fg);
  box-shadow: 0 1px 2px rgba(0, 0, 0, .14);
 }
 button.primary:hover:not(:disabled) { background: var(--btn-hover); border-color: var(--btn-hover); }
 button.danger { color: var(--danger); }
 button.danger:hover:not(:disabled) { background: var(--danger-soft); border-color: rgba(255, 97, 97, .35); }
 button.icon-btn { width: 34px; padding: 0; color: var(--ink-muted); }
 button.icon-btn:hover:not(:disabled) { color: var(--ink); }
 button:disabled { opacity: .45; cursor: default; }

 /* Toggle Switch */
 .toggle-list { border: 1px solid var(--hairline); border-radius: 10px; overflow: hidden; background: var(--surface-2); }
 .toggle-row {
  display: flex; align-items: center; justify-content: space-between; gap: 16px;
  padding: 11px 14px; border-bottom: 1px solid var(--hairline); cursor: pointer;
  transition: background .12s;
 }
 .toggle-row:last-child { border-bottom: none; }
 .toggle-row:hover { background: var(--surface-3); }
 .toggle-meta { min-width: 0; }
 .toggle-title { display: flex; align-items: center; gap: 7px; font-size: 13px; font-weight: 500; color: var(--ink); flex-wrap: wrap; }
 .toggle-sub { font-size: 12px; color: var(--ink-muted); margin-top: 2px; }
 .sw { position: relative; flex: 0 0 38px; width: 38px; height: 22px; }
 .sw input { opacity: 0; width: 0; height: 0; position: absolute; }
 .sw-track {
  position: absolute; inset: 0; border-radius: 999px;
  background: var(--hairline-strong); transition: background .18s;
 }
 .sw-track::after {
  content: ""; position: absolute; left: 3px; top: 3px; width: 16px; height: 16px;
  border-radius: 50%; background: #fff; box-shadow: 0 1px 3px rgba(0, 0, 0, .3);
  transition: transform .18s cubic-bezier(.22, 1, .36, 1);
 }
 .sw input:checked + .sw-track { background: var(--accent); }
 .sw input:checked + .sw-track::after { transform: translateX(16px); }
 .sw input:focus-visible + .sw-track { box-shadow: 0 0 0 3px var(--accent-soft); }

 /* Protocol Cards */
 .proto-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; margin-bottom: 14px; }
 .proto-card {
  display: flex; align-items: center; justify-content: space-between; gap: 10px;
  padding: 11px 13px; border: 1px solid var(--hairline); border-radius: 10px;
  background: var(--surface-2); cursor: pointer; transition: border-color .15s, background .15s;
 }
 .proto-card:hover { border-color: var(--hairline-strong); background: var(--surface-3); }
 .proto-card.on { border-color: var(--accent-border); background: var(--accent-soft); }
 .proto-name { font-size: 13px; font-weight: 600; color: var(--ink); }
 .proto-path { font-family: var(--font-mono); font-size: 11px; color: var(--ink-muted); margin-top: 2px; }

 /* Key Pool Rows */
 .key-row {
  display: grid; grid-template-columns: 30px minmax(110px, 1fr) minmax(200px, 2.5fr) auto auto;
  gap: 8px; align-items: center; padding: 9px 10px; margin-bottom: 8px;
  border: 1px solid var(--hairline); border-radius: 10px; background: var(--surface-2);
  transition: border-color .15s;
 }
 .key-row:hover { border-color: var(--hairline-strong); }
 .key-idx {
  width: 24px; height: 24px; border-radius: 6px; display: grid; place-items: center;
  font-family: var(--font-mono); font-size: 11px; font-weight: 600;
  background: var(--surface-3); color: var(--ink-muted); border: 1px solid var(--hairline);
 }

 /* Whitelist Chips */
 .bar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-bottom: 10px; }
 .bar .grow { flex: 1 1 220px; }
 .chip-box {
  border: 1px solid var(--hairline); border-radius: 10px; padding: 10px 12px;
  min-height: 52px; max-height: 260px; overflow: auto; background: var(--surface-2);
  display: flex; flex-wrap: wrap; gap: 7px; align-content: flex-start;
 }
 .tag {
  display: inline-flex; align-items: center; gap: 6px; max-width: 100%;
  padding: 4px 6px 4px 10px; border-radius: 7px;
  border: 1px solid var(--hairline-strong); background: var(--surface-1);
  font-family: var(--font-mono); font-size: 12px; color: var(--ink);
 }
 .tag span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
 .tag .x {
  border: none; background: none; color: var(--ink-subtle); cursor: pointer;
  width: 18px; height: 18px; border-radius: 4px; display: grid; place-items: center;
  font-size: 14px; line-height: 1; padding: 0;
 }
 .tag .x:hover { color: var(--danger); background: var(--danger-soft); }

 .empty {
  width: 100%; padding: 14px 12px; color: var(--ink-muted); font-size: 12.5px;
  text-align: center; border: 1px dashed var(--hairline-strong); border-radius: 8px;
 }
 .prefix-box {
  display: grid; grid-template-columns: minmax(200px, 1fr) auto; gap: 10px; align-items: end;
  margin-bottom: 12px;
 }
 .preview-pill {
  height: 36px; padding: 0 12px; border-radius: 8px; display: inline-flex; align-items: center; gap: 6px;
  border: 1px solid var(--accent-border); background: var(--accent-soft);
  font-family: var(--font-mono); font-size: 12px; color: var(--ink);
 }

 /* Collapsible Advanced Section */
 details.adv {
  border: 1px solid var(--hairline); border-radius: 14px; background: var(--surface-1);
  margin: 0 0 14px; box-shadow: var(--shadow-sm); overflow: hidden;
 }
 details.adv summary {
  list-style: none; cursor: pointer; padding: 15px 20px;
  display: flex; align-items: center; justify-content: space-between; gap: 12px;
  user-select: none; transition: background .15s;
 }
 details.adv summary::-webkit-details-marker { display: none; }
 details.adv summary:hover { background: var(--surface-2); }
 .chev { transition: transform .18s ease; color: var(--ink-muted); flex: 0 0 auto; }
 details.adv[open] .chev { transform: rotate(180deg); }
 .adv-body { padding: 4px 20px 20px; border-top: 1px solid var(--hairline); }
 .adv-sub { font-size: 12px; font-weight: 600; color: var(--ink-subtle); text-transform: uppercase; letter-spacing: .06em; margin: 16px 0 10px; }

 /* Inline checkbox */
 .check { display: inline-flex; align-items: center; gap: 7px; font-size: 13px; color: var(--ink); cursor: pointer; }
 .check input { accent-color: var(--accent); width: 15px; height: 15px; cursor: pointer; }

 .muted { color: var(--ink-muted); font-size: 12.5px; }
 .err { color: var(--danger); font-size: 12.5px; }
 .ok { color: var(--ok); font-size: 12.5px; }

 /* Floating Frosted Footer */
 footer {
  position: fixed; left: 0; right: 0; bottom: 0; z-index: 20;
  padding: 12px 16px; pointer-events: none;
 }
 footer .in {
  pointer-events: auto; max-width: 920px; margin: 0 auto; padding: 10px 14px 10px 18px;
  display: flex; gap: 10px; align-items: center;
  border: 1px solid var(--hairline-strong); border-radius: 12px;
  background: var(--footer-bg);
  -webkit-backdrop-filter: saturate(180%) blur(14px); backdrop-filter: saturate(180%) blur(14px);
  box-shadow: var(--shadow-lg); transition: border-color .2s;
 }
 footer.dirty .in { border-color: var(--accent-border); }
 footer .msg { flex: 1 1 auto; font-size: 12.5px; display: flex; align-items: center; gap: 8px; }
 .dirty-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--accent); display: none; flex: 0 0 7px; }
 footer.dirty .dirty-dot { display: inline-block; box-shadow: 0 0 0 3px var(--accent-soft); }

 /* Command-Palette Modal Picker */
 .overlay {
  position: fixed; inset: 0; z-index: 40;
  background: rgba(0, 0, 0, .55);
  -webkit-backdrop-filter: blur(4px); backdrop-filter: blur(4px);
  display: flex; align-items: center; justify-content: center; padding: 16px;
 }
 .dialog {
  background: var(--surface-1); color: var(--ink);
  border: 1px solid var(--hairline-strong); border-radius: 14px;
  width: min(740px, 100%); max-height: calc(100vh - 36px);
  display: flex; flex-direction: column; box-shadow: var(--shadow-lg); overflow: hidden;
 }
 .dialog .hd { padding: 14px 16px 10px; border-bottom: 1px solid var(--hairline); background: var(--surface-2); }
 .dialog .bd { padding: 6px 12px; overflow: auto; flex: 1 1 auto; }
 .dialog .ft { padding: 11px 16px; display: flex; gap: 8px; align-items: center; border-top: 1px solid var(--hairline); background: var(--surface-2); }
 .pick {
  display: flex; align-items: center; gap: 10px; padding: 8px 8px;
  border-radius: 8px; cursor: pointer; transition: background .1s;
 }
 .pick:hover { background: var(--surface-2); }
 .pick input { accent-color: var(--accent); width: 15px; height: 15px; flex: 0 0 15px; }
 .pick .id { font-family: var(--font-mono); font-size: 12.5px; color: var(--ink); }
 .pick .nm { color: var(--ink-muted); font-size: 12px; }
 .chip {
  font-family: var(--font-mono); font-size: 11px; padding: 1px 7px; border-radius: 999px;
  border: 1px solid var(--hairline-strong); background: var(--surface-2); color: var(--ink-muted);
 }
 .chip.m-flex { color: var(--ok); background: var(--ok-soft); border-color: transparent; }
 .chip.m-ultrafast, .chip.m-fast { color: var(--warn); background: var(--warn-soft); border-color: transparent; }
 .chip.m-priority { color: var(--accent); background: var(--accent-soft); border-color: transparent; }
 .chip.m-router { color: var(--info); background: var(--info-soft); border-color: transparent; }
 .sp { flex: 1 1 auto; }
 [hidden] { display: none !important; }
 @media (max-width: 720px) {
  .stats, .proto-grid { grid-template-columns: 1fr; }
  .key-row { grid-template-columns: 1fr; }
  .key-idx { display: none; }
  .prefix-box { grid-template-columns: 1fr; }
 }
</style>
</head>
<body>
<div class="wrap">
<header class="hero">
  <div class="brand">
    <div class="logo" aria-hidden="true">
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none"><path d="M12 2.5L14.4 9.1L21 11.5L14.4 13.9L12 20.5L9.6 13.9L3 11.5L9.6 9.1L12 2.5Z" fill="#ffba50"/><circle cx="18.5" cy="5.5" r="1.5" fill="#f69ad1"/></svg>
    </div>
    <div class="brand-txt">
      <div class="brand-title">
        <h1>Fireworks Nexus 设置</h1>
        <span class="pill accent">fireworks-nexus</span>
      </div>
      <div class="brand-sub">管理 Fireworks Nexus 订阅 Key 池、动态模型目录与三协议路由转发</div>
    </div>
  </div>
  <div class="hero-right">
    <span id="conn-pill" class="pill"><span class="dot"></span><span id="conn">未连接</span></span>
    <button id="change-key" class="link" type="button" hidden>更换管理密钥</button>
  </div>
</header>

<section id="auth-box" class="card" hidden>
  <div class="sec-hd">
    <div>
      <h2>连接管理接口</h2>
      <p class="sec-desc">设置页通过管理接口读写本插件配置。若登录面板时勾选了“记住密码”，这里会自动复用；否则请粘贴一次 CPA 管理密钥或 CPAMP 管理员密钥。</p>
    </div>
  </div>
  <div class="bar">
    <input class="grow" type="password" id="auth-key" placeholder="CPA 管理密钥 / CPAMP 管理员密钥" autocomplete="current-password">
    <label class="check"><input type="checkbox" id="auth-remember">本次浏览器会话记住</label>
    <button id="auth-go" class="b primary" type="button">连接</button>
  </div>
  <div id="auth-err" class="err"></div>
</section>

<div id="form" hidden>
  <div class="stats">
    <div class="stat">
      <div class="stat-k"><span>API Key 池</span><span class="code-tag">api-keys</span></div>
      <div id="st-keys" class="stat-v">0 个 Key</div>
      <div id="st-keys-sub" class="stat-s">无 Key 时插件保持空闲</div>
    </div>
    <div class="stat">
      <div class="stat-k"><span>模型白名单</span><span class="code-tag">models-whitelist</span></div>
      <div id="st-wl" class="stat-v">全部开放</div>
      <div id="st-wl-sub" class="stat-s">发布目录中的全部模型</div>
    </div>
    <div class="stat">
      <div class="stat-k"><span>协议与前缀</span><span class="code-tag">protocols</span></div>
      <div id="st-proto" class="stat-v">3 / 3 已启用</div>
      <div id="st-proto-sub" class="stat-s mono">fireworks-nexus/*</div>
    </div>
  </div>

  <section class="card">
    <div class="sec-hd">
      <div>
        <div class="sec-title"><h2>Nexus API Key</h2><span class="code-tag">api-keys</span></div>
        <p class="sec-desc">请使用在 nexus.fireworks.ai 设置页创建的长期 Nexus API Key（fw_...），支持 ${ENV_VAR} 环境变量引用。</p>
      </div>
      <button id="key-add" class="b primary" type="button">＋ 添加 Key</button>
    </div>
    <div id="keys"></div>
  </section>

  <section class="card">
    <div class="sec-hd">
      <div>
        <div class="sec-title"><h2>模型白名单</h2><span class="code-tag">models-whitelist</span></div>
        <p class="sec-desc">留空表示发布目录中的全部模型；配置后仅对外暴露所选模型。</p>
      </div>
      <div style="display:flex;gap:8px;flex-wrap:wrap">
        <button id="wl-pick" class="b primary" type="button">选择模型…</button>
        <button id="wl-clear" class="b danger" type="button">清空</button>
      </div>
    </div>
    <div class="bar">
      <input class="grow" type="text" id="wl-manual" placeholder="手动添加模型 ID，例如 auto、glm-latest 或 fireworks-nexus/glm-latest">
      <button id="wl-add" class="b" type="button">添加</button>
    </div>
    <div id="wl" class="chip-box"></div>
    <div id="wl-count" class="muted" style="margin-top:8px"></div>
  </section>

  <section class="card">
    <div class="sec-hd">
      <div>
        <div class="sec-title"><h2>协议通道、前缀与目录策略</h2></div>
        <p class="sec-desc">控制客户端协议转发、对外模型命名以及 Serverless 目录过滤行为。</p>
      </div>
    </div>

    <div class="proto-grid">
      <label class="proto-card" id="pc-chat">
        <div>
          <div class="proto-name">OpenAI Chat</div>
          <div class="proto-path">/chat/completions</div>
        </div>
        <span class="sw"><input type="checkbox" id="p-chat" data-key="protocols"><span class="sw-track"></span></span>
      </label>
      <label class="proto-card" id="pc-messages">
        <div>
          <div class="proto-name">Anthropic Messages</div>
          <div class="proto-path">/messages</div>
        </div>
        <span class="sw"><input type="checkbox" id="p-messages" data-key="protocols"><span class="sw-track"></span></span>
      </label>
      <label class="proto-card" id="pc-responses">
        <div>
          <div class="proto-name">OpenAI Responses</div>
          <div class="proto-path">/responses</div>
        </div>
        <span class="sw"><input type="checkbox" id="p-responses" data-key="protocols"><span class="sw-track"></span></span>
      </label>
    </div>

    <div class="f" style="margin-bottom:12px">
      <span class="t">模型前缀 <span class="code-tag">model-prefix.value</span></span>
      <div class="ctrl-row">
        <input type="text" id="prefix-value" data-key="model-prefix" placeholder="fireworks-nexus">
        <div class="preview-pill" title="对外模型名预览"><span class="muted" style="font-family:var(--font-ui)">预览</span><span id="prefix-preview">fireworks-nexus/auto</span></div>
      </div>
      <span>对外模型名格式：前缀/模型；留空默认 fireworks-nexus</span>
    </div>

    <div class="toggle-list">
      <label class="toggle-row">
        <div class="toggle-meta">
          <div class="toggle-title">启用模型前缀 <span class="code-tag">model-prefix.enabled</span></div>
          <div class="toggle-sub">开启后以 &lt;前缀&gt;/&lt;模型&gt; 发布，关闭后直接发布短模型名</div>
        </div>
        <span class="sw"><input type="checkbox" id="prefix-enabled" data-key="model-prefix"><span class="sw-track"></span></span>
      </label>
      <label class="toggle-row">
        <div class="toggle-meta">
          <div class="toggle-title">响应模型名还原 <span class="code-tag">model-prefix.apply-to-response</span></div>
          <div class="toggle-sub">将上游返回的长路由 ID 还原为客户端请求的模型名（auto 实际路由到的底层模型保持原样）</div>
        </div>
        <span class="sw"><input type="checkbox" id="prefix-response" data-key="model-prefix"><span class="sw-track"></span></span>
      </label>
      <label class="toggle-row">
        <div class="toggle-meta">
          <div class="toggle-title">仅保留编程模型与路由 <span class="code-tag">catalog.coding-only</span></div>
          <div class="toggle-sub">过滤非 coding 标签模型，保留同基座的 flex / fast / ultrafast / priority 档</div>
        </div>
        <span class="sw"><input type="checkbox" id="coding-only" data-key="catalog"><span class="sw-track"></span></span>
      </label>
      <label class="toggle-row">
        <div class="toggle-meta">
          <div class="toggle-title">生成 Priority 加速后缀 <span class="code-tag">catalog.priority-suffix</span></div>
          <div class="toggle-sub">为支持 Priority 档的模型生成 :priority 虚拟后缀，请求时自动注入 service_tier</div>
        </div>
        <span class="sw"><input type="checkbox" id="priority-suffix" data-key="catalog"><span class="sw-track"></span></span>
      </label>
      <label class="toggle-row">
        <div class="toggle-meta">
          <div class="toggle-title">目录刷新失败降级保留 <span class="code-tag">catalog.stale-while-unavailable</span></div>
          <div class="toggle-sub">上游目录接口异常时继续沿用上一份可用快照，避免模型列表被清空</div>
        </div>
        <span class="sw"><input type="checkbox" id="stale" data-key="catalog"><span class="sw-track"></span></span>
      </label>
    </div>
  </section>

  <details class="adv" id="adv-box">
    <summary>
      <div>
        <div class="sec-title"><h2>高级设置</h2><span id="adv-badge" class="pill" hidden></span></div>
        <div class="sec-desc">自定义上游网关地址、目录刷新间隔、流式超时与响应体大小上限</div>
      </div>
      <svg class="chev" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 12 15 18 9"/></svg>
    </summary>
    <div class="adv-body">
      <div class="adv-sub">上游与目录</div>
      <div class="grid">
        <label class="f"><span class="t">网关根地址 <span class="code-tag">base-url</span></span><input type="text" id="base-url" data-key="base-url" placeholder="https://api.fireworks.ai"><span>留空 = https://api.fireworks.ai（US 区域可填 https://us.api.fireworks.ai）</span></label>
        <label class="f"><span class="t">模型目录地址 <span class="code-tag">catalog-url</span></span><input type="text" id="catalog-url" data-key="catalog-url" placeholder="https://api.fireworks.ai/v1/serverless/models"><span>留空 = {base-url}/v1/serverless/models</span></label>
        <label class="f"><span class="t">目录刷新间隔 <span class="code-tag">catalog.refresh-interval</span></span><input type="text" id="refresh-interval" data-key="catalog" placeholder="15m"><span>最小 1m；留空 = 15m</span></label>
      </div>

      <div class="adv-sub">超时与限制</div>
      <div class="grid">
        <label class="f"><span class="t">请求建连超时 <span class="code-tag">request-timeout</span></span><input type="text" id="request-timeout" data-key="request-timeout" placeholder="5m"><span>非流式请求与流建立超时；留空 = 5m</span></label>
        <label class="f"><span class="t">流静音超时 <span class="code-tag">stream-idle-timeout</span></span><input type="text" id="stream-idle-timeout" data-key="stream-idle-timeout" placeholder="5m"><span>相邻流式数据块的最大间隔；留空 = 5m</span></label>
        <label class="f"><span class="t">单流总时长上限 <span class="code-tag">max-stream-duration</span></span><input type="text" id="max-stream-duration" data-key="max-stream-duration" placeholder="30m"><span>单个流的最长持续时间；留空 = 30m</span></label>
        <label class="f"><span class="t">响应体上限 <span class="code-tag">max-response-bytes</span></span><input type="text" id="max-response-bytes" data-key="max-response-bytes" placeholder="67108864" inputmode="numeric"><span>单位字节；留空 = 64 MiB</span></label>
      </div>

      <div class="toggle-list" style="margin-top:14px">
        <label class="toggle-row">
          <div class="toggle-meta">
            <div class="toggle-title">允许明文 HTTP 上游 <span class="code-tag">allow-http</span></div>
            <div class="toggle-sub">仅用于本地调试或内网网关代理，生产环境建议保持关闭</div>
          </div>
          <span class="sw"><input type="checkbox" id="allow-http" data-key="allow-http"><span class="sw-track"></span></span>
        </label>
      </div>
    </div>
  </details>
</div>
</div>

<footer id="footer" hidden>
  <div class="in">
    <span class="msg"><span class="dirty-dot"></span><span id="msg" class="muted"></span></span>
    <button id="reload" class="b" type="button">放弃更改</button>
    <button id="save" class="b primary" type="button">保存配置</button>
  </div>
</footer>

<div id="picker" class="overlay" hidden>
  <div class="dialog" role="dialog" aria-modal="true" aria-labelledby="picker-title">
    <div class="hd">
      <div class="bar" style="margin-bottom:10px"><h2 id="picker-title" style="margin:0">选择模型</h2><span class="sp"></span><span id="picker-src" class="muted"></span></div>
      <div class="bar" style="margin-bottom:0">
        <input class="grow" type="text" id="picker-q" placeholder="搜索模型 ID / 名称，例如 deepseek、glm、flex">
        <button id="picker-all" class="b" type="button">全选当前</button>
        <button id="picker-none" class="b" type="button">清空</button>
      </div>
    </div>
    <div class="bd" id="picker-list"></div>
    <div class="ft"><span id="picker-count" class="muted"></span><span class="sp"></span><button id="picker-cancel" class="b" type="button">取消</button><button id="picker-ok" class="b primary" type="button">确定</button></div>
  </div>
</div>

<script>
(function () {
  'use strict';
  var PLUGIN_ID = (function () {
    var m = /\/v0\/resource\/plugins\/([^\/]+)\//.exec(window.location.pathname);
    return m ? decodeURIComponent(m[1]) : '__PLUGIN_ID__';
  })();
  var CONFIG_URL = '/v0/management/plugins/' + encodeURIComponent(PLUGIN_ID) + '/config';
  var MODELS_URL = '/v0/management/fireworks-nexus/models';
  var SESSION_KEY = 'fireworks-nexus-settings-key';
  var DEFAULTS = { 'request-timeout': '5m', 'stream-idle-timeout': '5m', 'max-stream-duration': '30m' };
  function $(id) { return document.getElementById(id); }
  var S = { key: '', loaded: null, dirty: {}, keys: [], whitelist: [], picker: null };

  var LANGUAGE_KEY = 'cli-proxy-language';
  function panelLanguage() {
    var value = '';
    try {
      var raw = window.localStorage.getItem(LANGUAGE_KEY);
      if (raw) {
        try {
          var parsed = JSON.parse(raw);
          value = typeof parsed === 'string' ? parsed : ((parsed && parsed.state && parsed.state.language) || (parsed && parsed.language) || '');
        } catch (e) { value = raw; }
      }
    } catch (e) {}
    return String(value || navigator.language || '').toLowerCase();
  }
  var ZH = panelLanguage().indexOf('zh') === 0;
  var EN = {
    'Fireworks Nexus 设置': 'Fireworks Nexus Settings',
    '管理 Fireworks Nexus 订阅 Key 池、动态模型目录与三协议路由转发': 'Manage Fireworks Nexus API key pool, dynamic model catalog, and native protocol routing',
    '未连接': 'Not connected',
    '更换管理密钥': 'Change key',
    '连接管理接口': 'Connect to management API',
    '设置页通过管理接口读写本插件配置。若登录面板时勾选了“记住密码”，这里会自动复用；否则请粘贴一次 CPA 管理密钥或 CPAMP 管理员密钥。': 'This page reads and saves plugin config via the management API. Saved panel logins are reused automatically; otherwise paste your CPA management key or CPAMP admin key once.',
    'CPA 管理密钥 / CPAMP 管理员密钥': 'CPA management key / CPAMP admin key',
    '本次浏览器会话记住': 'Remember for this browser session',
    '连接': 'Connect',
    'API Key 池': 'API Key Pool',
    '无 Key 时插件保持空闲': 'Idle until at least one key is added',
    '已配置多账号 Key 池': 'Active multi-key pool',
    '模型白名单': 'Models Whitelist',
    '全部开放': 'All Models',
    '发布目录中的全部模型': 'Publishing all catalog models',
    '仅发布白名单内模型': 'Restricted to selected models',
    '协议与前缀': 'Protocols & Prefix',
    '无前缀': 'No prefix',
    '＋ 添加 Key': '+ Add key',
    '请使用在 nexus.fireworks.ai 设置页创建的长期 Nexus API Key（fw_...），支持 ${ENV_VAR} 环境变量引用。': 'Use a long-lived Nexus API key (fw_...) from nexus.fireworks.ai Settings. Supports ${ENV_VAR} references.',
    '留空表示发布目录中的全部模型；配置后仅对外暴露所选模型。': 'Empty publishes all catalog models; otherwise only selected models are exposed.',
    '选择模型…': 'Select models…',
    '清空': 'Clear',
    '手动添加模型 ID，例如 auto、glm-latest 或 fireworks-nexus/glm-latest': 'Add model ID manually, e.g. auto, glm-latest, or fireworks-nexus/glm-latest',
    '添加': 'Add',
    '协议通道、前缀与目录策略': 'Protocols, Prefix & Catalog',
    '控制客户端协议转发、对外模型命名以及 Serverless 目录过滤行为。': 'Configure protocol endpoints, public model naming, and serverless catalog filters.',
    '模型前缀': 'Model prefix',
    '对外模型名格式：前缀/模型；留空默认 fireworks-nexus': 'Public model format: prefix/model; empty defaults to fireworks-nexus',
    '预览': 'Preview',
    '启用模型前缀': 'Enable model prefix',
    '开启后以 <前缀>/<模型> 发布，关闭后直接发布短模型名': 'Publish as <prefix>/<model> when enabled, or short model IDs when disabled',
    '响应模型名还原': 'Restore response model name',
    '将上游返回的长路由 ID 还原为客户端请求的模型名（auto 实际路由到的底层模型保持原样）': 'Rewrite echoed upstream wire IDs back to the requested model ID (real auto substitutions stay visible)',
    '仅保留编程模型与路由': 'Coding models and routers only',
    '过滤非 coding 标签模型，保留同基座的 flex / fast / ultrafast / priority 档': 'Keep coding-tagged models and their flex / fast / ultrafast / priority lanes',
    '生成 Priority 加速后缀': 'Expose :priority suffix',
    '为支持 Priority 档的模型生成 :priority 虚拟后缀，请求时自动注入 service_tier': 'Add :priority virtual suffix for priority-capable models and inject service_tier',
    '目录刷新失败降级保留': 'Keep catalog on refresh failure',
    '上游目录接口异常时继续沿用上一份可用快照，避免模型列表被清空': 'Retain the last good snapshot if upstream catalog refresh fails',
    '高级设置': 'Advanced Settings',
    '自定义上游网关地址、目录刷新间隔、流式超时与响应体大小上限': 'Custom gateway URLs, catalog refresh interval, stream timeouts, and response limits',
    '上游与目录': 'Upstream & Catalog',
    '网关根地址': 'Gateway Base URL',
    '留空 = https://api.fireworks.ai（US 区域可填 https://us.api.fireworks.ai）': 'Empty = https://api.fireworks.ai (use https://us.api.fireworks.ai for US residency)',
    '模型目录地址': 'Catalog URL',
    '留空 = {base-url}/v1/serverless/models': 'Empty = {base-url}/v1/serverless/models',
    '目录刷新间隔': 'Refresh Interval',
    '最小 1m；留空 = 15m': 'Minimum 1m; empty = 15m',
    '超时与限制': 'Timeouts & Limits',
    '请求建连超时': 'Request Timeout',
    '非流式请求与流建立超时；留空 = 5m': 'Non-stream request and stream start timeout; empty = 5m',
    '流静音超时': 'Stream Idle Timeout',
    '相邻流式数据块的最大间隔；留空 = 5m': 'Max gap between stream chunks; empty = 5m',
    '单流总时长上限': 'Max Stream Duration',
    '单个流的最长持续时间；留空 = 30m': 'Max duration of a single stream; empty = 30m',
    '响应体上限': 'Max Response Bytes',
    '单位字节；留空 = 64 MiB': 'Bytes; empty = 64 MiB',
    '允许明文 HTTP 上游': 'Allow HTTP upstream',
    '仅用于本地调试或内网网关代理，生产环境建议保持关闭': 'For local testing only; keep disabled in production',
    '放弃更改': 'Discard',
    '保存配置': 'Save Changes',
    '选择模型': 'Select Models',
    '搜索模型 ID / 名称，例如 deepseek、glm、flex': 'Search model ID / name, e.g. deepseek, glm, flex',
    '全选当前': 'Select shown',
    '取消': 'Cancel',
    '确定': 'Apply',
    '连接中…': 'Connecting…',
    '密钥无效（HTTP {status}）。在 CPAMP 中请使用 CPAMP 管理员密钥。': 'Invalid key (HTTP {status}). In CPAMP, use the CPAMP admin key.',
    '读取配置失败（HTTP {status}）：{detail}': 'Failed to read config (HTTP {status}): {detail}',
    '已连接（复用面板登录）': 'Connected (panel login)',
    '已连接': 'Connected',
    '请求失败：{detail}': 'Request failed: {detail}',
    '有 {n} 项未保存更改': '{n} unsaved change(s)',
    '配置已同步': 'Configuration synced',
    '{n} 个 Key': '{n} Key(s)',
    '已选 {n} 个': '{n} selected',
    '{n} / 3 已启用': '{n} / 3 enabled',
    '{n} 项已自定义': '{n} customized',
    '尚未配置 Key（插件当前空闲）。点击右上角“添加 Key”开始配置。': 'No key configured (plugin idle). Click "+ Add key" to begin.',
    '名称（可选），例如 Pro-1': 'Label (optional), e.g. Pro-1',
    'fw_xxxxxxxxxxxxxxxx 或 ${FIREWORKS_NEXUS_API_KEY}': 'fw_xxxxxxxxxxxxxxxx or ${FIREWORKS_NEXUS_API_KEY}',
    '显示': 'Show',
    '隐藏': 'Hide',
    '删除': 'Remove',
    '白名单为空：当前发布目录中的全部模型。点击“选择模型…”可按需筛选。': 'Whitelist empty: all catalog models are exposed. Click "Select models…" to filter.',
    '已选 {n} 个模型，仅这些模型对外发布并可调用': '{n} selected; only these models are published and callable',
    '正在获取模型目录…': 'Fetching model catalog…',
    '获取模型失败（HTTP {status}）。可关闭对话框后手动添加模型 ID。': 'Failed to fetch models (HTTP {status}). Close this dialog to add IDs manually.',
    '当前目录中不存在': 'Not in current catalog',
    '实时目录': 'Live catalog',
    '插件缓存目录': 'Cached catalog',
    '{source} · {n} 个模型': '{source} · {n} models',
    '{text} · 实时获取失败：{detail}': '{text} · live fetch failed: {detail}',
    '没有匹配的模型': 'No matching models',
    '模型目录为空': 'Model catalog is empty',
    '已勾选 {n} 个（不勾选 = 全部模型可用）': '{n} checked (none checked = all models available)',
    '{name} 不是有效的 http(s) 地址': '{name} is not a valid http(s) URL',
    '{name} 使用 http:// 时需要同时勾选 allow-http': '{name} uses http:// and requires allow-http',
    '第 {n} 个 Key 只有名称没有值': 'Key {n} has a name but no value',
    'Key 重复：第 {n} 个': 'Key {n} is duplicated',
    'catalog.refresh-interval 需为至少 1m 的时长，例如 15m': 'catalog.refresh-interval must be at least 1m, e.g. 15m',
    'model-prefix.value 只能包含字母、数字、. _ -，且以字母或数字开头': 'model-prefix.value may contain only letters, digits, . _ - and must start with a letter or digit',
    '{name} 不是有效时长，例如 5m、90s、1h30m': '{name} is not a valid duration, e.g. 5m, 90s, 1h30m',
    'stream-idle-timeout 不能大于 max-stream-duration': 'stream-idle-timeout must not exceed max-stream-duration',
    'max-response-bytes 需为正整数': 'max-response-bytes must be a positive integer',
    '；': '; ',
    '没有需要保存的更改': 'Nothing to save',
    '保存中…': 'Saving…',
    '管理密钥已失效，请重新输入': 'Management key expired. Please enter it again.',
    '保存失败（HTTP {status}）：{detail}': 'Save failed (HTTP {status}): {detail}',
    '已保存。CPA 正在自动重载插件，几秒后生效。': 'Saved. CPA is reloading the plugin.',
    '重新加载失败（HTTP {status}）': 'Reload failed (HTTP {status})',
    '请先粘贴管理密钥': 'Paste the management key first'
  };
  function t(text, vars) {
    var out = ZH ? text : (EN[text] || text);
    if (vars) Object.keys(vars).forEach(function (k) { out = out.split('{' + k + '}').join(String(vars[k])); });
    return out;
  }
  function translateStatic() {
    if (ZH) return;
    document.documentElement.lang = 'en';
    document.title = t(document.title);
    var walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    var node;
    while ((node = walker.nextNode())) {
      var tag = node.parentNode.nodeName;
      if (tag === 'SCRIPT' || tag === 'STYLE') continue;
      var key = node.nodeValue.trim();
      if (key && EN[key]) node.nodeValue = node.nodeValue.split(key).join(EN[key]);
    }
    Array.prototype.forEach.call(document.querySelectorAll('[placeholder]'), function (el) {
      if (EN[el.placeholder]) el.placeholder = EN[el.placeholder];
    });
  }
  translateStatic();
  window.addEventListener('storage', function (ev) {
    if (ev.key !== LANGUAGE_KEY) return;
    if (panelLanguage().indexOf('zh') === 0 !== ZH && !Object.keys(S.dirty).length) window.location.reload();
  });

  try {
    var th = JSON.parse(window.localStorage.getItem('cli-proxy-theme') || 'null');
    var mode = th && th.state && th.state.theme;
    if (mode === 'dark' || mode === 'light' || mode === 'white') document.documentElement.setAttribute('data-theme', mode);
  } catch (e) {}

  function panelKey() {
    try {
      var raw = window.localStorage.getItem('cli-proxy-auth');
      if (!raw) return '';
      var obj = null;
      if (raw.indexOf('enc::v2::') === 0 || raw.indexOf('enc::v1::') === 0) {
        var salt = 'cli-proxy-api-webui::secure-storage', host = window.location.host;
        var seeds = raw.indexOf('enc::v1::') === 0
          ? [salt + '|' + host + '|' + navigator.userAgent]
          : [salt + '|v2|' + host, salt + '|' + host];
        var bin = atob(raw.slice(9));
        for (var s = 0; s < seeds.length && !obj; s++) {
          var k = new TextEncoder().encode(seeds[s]);
          var out = new Uint8Array(bin.length);
          for (var i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i) ^ k[i % k.length];
          try { obj = JSON.parse(new TextDecoder().decode(out)); } catch (e) { obj = null; }
        }
      } else {
        obj = JSON.parse(raw);
      }
      var st = obj && (obj.state || obj);
      return st && typeof st.managementKey === 'string' ? st.managementKey.trim() : '';
    } catch (e) { return ''; }
  }
  function sessionKey() { try { return window.sessionStorage.getItem(SESSION_KEY) || ''; } catch (e) { return ''; } }

  function api(method, url, body) {
    var init = { method: method, headers: { 'Authorization': 'Bearer ' + S.key } };
    if (body !== undefined) { init.headers['Content-Type'] = 'application/json'; init.body = JSON.stringify(body); }
    return fetch(url, init).then(function (resp) {
      return resp.text().then(function (text) {
        var data = null;
        try { data = text ? JSON.parse(text) : null; } catch (e) { data = null; }
        return { status: resp.status, ok: resp.ok, data: data, text: text };
      });
    });
  }

  function setMsg(text, cls) { var m = $('msg'); m.textContent = text || ''; m.className = cls || 'muted'; }
  function updateDirtyUI() {
    var n = Object.keys(S.dirty).length;
    $('footer').className = n ? 'dirty' : '';
    if (n) setMsg(t('有 {n} 项未保存更改', { n: n }), 'muted');
  }
  function markDirty(key) { S.dirty[key] = true; updateDirtyUI(); updateOverview(); }

  function updateOverview() {
    var activeKeys = S.keys.filter(function (k) { return k.value.trim(); }).length;
    $('st-keys').textContent = t('{n} 个 Key', { n: activeKeys });
    $('st-keys-sub').textContent = activeKeys ? t('已配置多账号 Key 池') : t('无 Key 时插件保持空闲');

    $('st-wl').textContent = S.whitelist.length ? t('已选 {n} 个', { n: S.whitelist.length }) : t('全部开放');
    $('st-wl-sub').textContent = S.whitelist.length ? t('仅发布白名单内模型') : t('发布目录中的全部模型');

    var pc = ($('p-chat').checked ? 1 : 0) + ($('p-messages').checked ? 1 : 0) + ($('p-responses').checked ? 1 : 0);
    $('pc-chat').classList.toggle('on', $('p-chat').checked);
    $('pc-messages').classList.toggle('on', $('p-messages').checked);
    $('pc-responses').classList.toggle('on', $('p-responses').checked);
    $('st-proto').textContent = t('{n} / 3 已启用', { n: pc });

    var pe = $('prefix-enabled').checked;
    var pv = $('prefix-value').value.trim() || 'fireworks-nexus';
    $('prefix-preview').textContent = pe ? (pv + '/auto') : 'auto';
    $('st-proto-sub').textContent = pe ? (pv + '/*') : t('无前缀');

    var advIds = ['base-url', 'catalog-url', 'refresh-interval', 'request-timeout', 'stream-idle-timeout', 'max-stream-duration', 'max-response-bytes'];
    var advN = advIds.filter(function (id) { return $(id).value.trim() !== ''; }).length + ($('allow-http').checked ? 1 : 0);
    var ab = $('adv-badge');
    ab.hidden = !advN;
    if (advN) ab.textContent = t('{n} 项已自定义', { n: advN });
  }

  function showAuth(errText) {
    $('form').hidden = true; $('footer').hidden = true; $('auth-box').hidden = false; $('change-key').hidden = true;
    $('conn-pill').className = 'pill';
    $('conn').textContent = t('未连接');
    $('auth-err').textContent = errText || '';
    $('auth-key').focus();
  }

  function connect(key, source) {
    S.key = key;
    $('conn-pill').className = 'pill';
    $('conn').textContent = t('连接中…');
    return api('GET', CONFIG_URL).then(function (r) {
      if (r.status === 401 || r.status === 403) { S.key = ''; showAuth(source === 'panel' ? '' : t('密钥无效（HTTP {status}）。在 CPAMP 中请使用 CPAMP 管理员密钥。', { status: r.status })); return false; }
      if (!r.ok) { showAuth(t('读取配置失败（HTTP {status}）：{detail}', { status: r.status, detail: r.text.slice(0, 200) })); return false; }
      $('auth-box').hidden = true; $('form').hidden = false; $('footer').hidden = false; $('change-key').hidden = false;
      $('conn-pill').className = 'pill ok';
      $('conn').textContent = source === 'panel' ? t('已连接（复用面板登录）') : t('已连接');
      fill(r.data && typeof r.data === 'object' ? r.data : {});
      return true;
    }, function (err) { showAuth(t('请求失败：{detail}', { detail: err })); return false; });
  }

  function str(v) { return v === undefined || v === null ? '' : String(v); }
  function fill(cfg) {
    S.loaded = cfg; S.dirty = {};
    var rawKeys = Array.isArray(cfg['api-keys']) ? cfg['api-keys'] : [];
    S.keys = rawKeys.map(function (k) {
      if (typeof k === 'string') return { name: '', value: k };
      if (k && typeof k === 'object') return { name: str(k.name), value: str(k.value) };
      return { name: '', value: '' };
    }).filter(function (k) { return k.name || k.value; });
    renderKeys();
    S.whitelist = (Array.isArray(cfg['models-whitelist']) ? cfg['models-whitelist'] : []).map(str).filter(Boolean);
    renderWhitelist();
    $('base-url').value = str(cfg['base-url']);
    $('catalog-url').value = str(cfg['catalog-url']);
    var cat = cfg['catalog'] && typeof cfg['catalog'] === 'object' ? cfg['catalog'] : {};
    $('refresh-interval').value = str(cat['refresh-interval']);
    $('coding-only').checked = cat['coding-only'] !== false;
    $('priority-suffix').checked = cat['priority-suffix'] !== false;
    $('stale').checked = cat['stale-while-unavailable'] !== false;
    var mp = cfg['model-prefix'] && typeof cfg['model-prefix'] === 'object' ? cfg['model-prefix'] : {};
    $('prefix-value').value = str(mp.value);
    $('prefix-enabled').checked = mp.enabled !== false;
    $('prefix-response').checked = mp['apply-to-response'] !== false;
    syncPrefixResponse();
    var pr = cfg['protocols'] && typeof cfg['protocols'] === 'object' ? cfg['protocols'] : {};
    $('p-chat').checked = pr['chat-completions'] !== false;
    $('p-messages').checked = pr['messages'] !== false;
    $('p-responses').checked = pr['responses'] !== false;
    ['request-timeout', 'stream-idle-timeout', 'max-stream-duration', 'max-response-bytes'].forEach(function (k) { $(k).value = str(cfg[k]); });
    $('allow-http').checked = cfg['allow-http'] === true;
    $('footer').className = '';
    updateOverview();
    setMsg(t('配置已同步'), 'muted');
  }

  function renderKeys() {
    var box = $('keys');
    box.textContent = '';
    if (!S.keys.length) {
      var e = document.createElement('div'); e.className = 'empty'; e.textContent = t('尚未配置 Key（插件当前空闲）。点击右上角“添加 Key”开始配置。');
      box.appendChild(e);
    }
    S.keys.forEach(function (k, idx) {
      var row = document.createElement('div'); row.className = 'key-row';
      var badge = document.createElement('span'); badge.className = 'key-idx'; badge.textContent = String(idx + 1);
      var name = document.createElement('input'); name.type = 'text'; name.placeholder = t('名称（可选），例如 Pro-1'); name.value = k.name;
      name.addEventListener('input', function () { k.name = name.value; markDirty('api-keys'); });
      var val = document.createElement('input'); val.type = 'password'; val.className = 'mono'; val.placeholder = t('fw_xxxxxxxxxxxxxxxx 或 ${FIREWORKS_NEXUS_API_KEY}'); val.value = k.value; val.autocomplete = 'off'; val.spellcheck = false;
      val.addEventListener('input', function () { k.value = val.value; markDirty('api-keys'); });
      var eye = document.createElement('button'); eye.type = 'button'; eye.className = 'b'; eye.textContent = t('显示');
      eye.addEventListener('click', function () { var hidden = val.type === 'password'; val.type = hidden ? 'text' : 'password'; eye.textContent = hidden ? t('隐藏') : t('显示'); });
      var del = document.createElement('button'); del.type = 'button'; del.className = 'b danger'; del.textContent = t('删除');
      del.addEventListener('click', function () { S.keys.splice(idx, 1); markDirty('api-keys'); renderKeys(); });
      row.appendChild(badge); row.appendChild(name); row.appendChild(val); row.appendChild(eye); row.appendChild(del);
      box.appendChild(row);
    });
  }
  $('key-add').addEventListener('click', function () { S.keys.push({ name: '', value: '' }); markDirty('api-keys'); renderKeys(); var ins = $('keys').querySelectorAll('input[type=password]'); if (ins.length) ins[ins.length - 1].focus(); });

  function renderWhitelist() {
    var box = $('wl');
    box.textContent = '';
    if (!S.whitelist.length) {
      var e = document.createElement('div'); e.className = 'empty'; e.textContent = t('白名单为空：当前发布目录中的全部模型。点击“选择模型…”可按需筛选。');
      box.appendChild(e);
    }
    S.whitelist.forEach(function (id, idx) {
      var it = document.createElement('span'); it.className = 'tag';
      var s = document.createElement('span'); s.textContent = id;
      var x = document.createElement('button'); x.type = 'button'; x.className = 'x'; x.title = t('删除'); x.textContent = '×';
      x.addEventListener('click', function () { S.whitelist.splice(idx, 1); markDirty('models-whitelist'); renderWhitelist(); });
      it.appendChild(s); it.appendChild(x); box.appendChild(it);
    });
    $('wl-count').textContent = S.whitelist.length ? t('已选 {n} 个模型，仅这些模型对外发布并可调用', { n: S.whitelist.length }) : '';
  }
  $('wl-clear').addEventListener('click', function () { if (S.whitelist.length) { S.whitelist = []; markDirty('models-whitelist'); renderWhitelist(); } });
  function addManual() {
    var v = $('wl-manual').value.trim();
    if (!v) return;
    if (S.whitelist.indexOf(v) < 0) { S.whitelist.push(v); markDirty('models-whitelist'); renderWhitelist(); }
    $('wl-manual').value = '';
  }
  $('wl-add').addEventListener('click', addManual);
  $('wl-manual').addEventListener('keydown', function (ev) { if (ev.key === 'Enter') { ev.preventDefault(); addManual(); } });

  function openPicker() {
    S.picker = { models: [], selected: {} };
    S.whitelist.forEach(function (id) { S.picker.selected[id] = true; });
    $('picker').hidden = false; $('picker-q').value = ''; $('picker-src').textContent = '';
    var list = $('picker-list'); list.textContent = '';
    var l = document.createElement('div'); l.className = 'empty'; l.textContent = t('正在获取模型目录…'); list.appendChild(l);
    updatePickerCount();
    api('GET', MODELS_URL).then(function (r) {
      if (!S.picker) return;
      if (!r.ok || !r.data) { l.textContent = t('获取模型失败（HTTP {status}）。可关闭对话框后手动添加模型 ID。', { status: r.status }); return; }
      var models = Array.isArray(r.data.models) ? r.data.models : [];
      var known = {};
      models.forEach(function (m) { known[m.id] = m; if (m.publicId) known[m.publicId] = m; if (m.wireId) known[m.wireId] = m; });
      Object.keys(S.picker.selected).forEach(function (id) {
        var m = known[id];
        if (m && m.id !== id) { delete S.picker.selected[id]; S.picker.selected[m.id] = true; }
      });
      Object.keys(S.picker.selected).forEach(function (id) {
        if (!known[id]) models.push({ id: id, name: t('当前目录中不存在'), mode: '' });
      });
      S.picker.models = models;
      var srcText = t('{source} · {n} 个模型', { source: r.data.source === 'live' ? t('实时目录') : t('插件缓存目录'), n: models.length });
      $('picker-src').textContent = r.data.error ? t('{text} · 实时获取失败：{detail}', { text: srcText, detail: r.data.error }) : srcText;
      renderPicker();
      $('picker-q').focus();
    }, function (err) { l.textContent = t('请求失败：{detail}', { detail: err }); });
  }
  function hay(m) { return (m.id + ' ' + (m.publicId || '') + ' ' + (m.wireId || '') + ' ' + (m.name || '')).toLowerCase(); }
  function renderPicker() {
    var q = $('picker-q').value.trim().toLowerCase();
    var list = $('picker-list'); list.textContent = '';
    var shown = 0;
    S.picker.models.forEach(function (m) {
      if (q && hay(m).indexOf(q) < 0) return;
      shown++;
      var row = document.createElement('label'); row.className = 'pick';
      var cb = document.createElement('input'); cb.type = 'checkbox'; cb.checked = !!S.picker.selected[m.id];
      cb.addEventListener('change', function () { if (cb.checked) S.picker.selected[m.id] = true; else delete S.picker.selected[m.id]; updatePickerCount(); });
      var id = document.createElement('span'); id.className = 'id'; id.textContent = m.id;
      row.appendChild(cb); row.appendChild(id);
      if (m.name && m.name !== m.id) { var nm = document.createElement('span'); nm.className = 'nm'; nm.textContent = m.name; row.appendChild(nm); }
      var sp = document.createElement('span'); sp.className = 'sp'; row.appendChild(sp);
      if (m.mode) { var c = document.createElement('span'); c.className = 'chip m-' + m.mode; c.textContent = m.mode; row.appendChild(c); }
      if (m.context) { var cx = document.createElement('span'); cx.className = 'chip'; cx.textContent = Math.round(m.context / 1000) + 'K'; row.appendChild(cx); }
      list.appendChild(row);
    });
    if (!shown) { var e = document.createElement('div'); e.className = 'empty'; e.textContent = S.picker.models.length ? t('没有匹配的模型') : t('模型目录为空'); list.appendChild(e); }
    updatePickerCount();
  }
  function updatePickerCount() { if (S.picker) $('picker-count').textContent = t('已勾选 {n} 个（不勾选 = 全部模型可用）', { n: Object.keys(S.picker.selected).length }); }
  function closePicker() { $('picker').hidden = true; S.picker = null; }
  $('wl-pick').addEventListener('click', openPicker);
  $('picker-q').addEventListener('input', function () { if (S.picker) renderPicker(); });
  $('picker-all').addEventListener('click', function () {
    var q = $('picker-q').value.trim().toLowerCase();
    S.picker.models.forEach(function (m) { if (!q || hay(m).indexOf(q) >= 0) S.picker.selected[m.id] = true; });
    renderPicker();
  });
  $('picker-none').addEventListener('click', function () { S.picker.selected = {}; renderPicker(); });
  $('picker-cancel').addEventListener('click', closePicker);
  $('picker').addEventListener('click', function (ev) { if (ev.target === $('picker')) closePicker(); });
  document.addEventListener('keydown', function (ev) { if (ev.key === 'Escape' && S.picker) closePicker(); });
  $('picker-ok').addEventListener('click', function () {
    var next = [];
    S.picker.models.forEach(function (m) { if (S.picker.selected[m.id] && next.indexOf(m.id) < 0) next.push(m.id); });
    S.whitelist = next; markDirty('models-whitelist'); renderWhitelist(); closePicker();
  });

  document.addEventListener('input', function (ev) { var k = ev.target && ev.target.getAttribute && ev.target.getAttribute('data-key'); if (k) markDirty(k); });
  document.addEventListener('change', function (ev) { var k = ev.target && ev.target.getAttribute && ev.target.getAttribute('data-key'); if (k) markDirty(k); });
  function syncPrefixResponse() {}

  function parseDur(s) {
    if (!s) return 0;
    var re = /(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/g, m, total = 0, pos = 0;
    var mult = { ns: 1e-6, us: 1e-3, 'µs': 1e-3, ms: 1, s: 1000, m: 60000, h: 3600000 };
    while ((m = re.exec(s)) !== null) {
      if (m.index !== pos) return NaN;
      pos = re.lastIndex;
      total += parseFloat(m[1]) * mult[m[2]];
    }
    return pos === s.length ? total : NaN;
  }
  function urlCheck(v, name, errs) {
    if (!v) return;
    try {
      var u = new URL(v);
      if ((u.protocol !== 'https:' && u.protocol !== 'http:') || !u.host || u.search || u.hash || u.username || u.password) {
        errs.push(t('{name} 不是有效的 http(s) 地址', { name: name }));
      } else if (u.protocol === 'http:' && !$('allow-http').checked) {
        errs.push(t('{name} 使用 http:// 时需要同时勾选 allow-http', { name: name }));
      }
    } catch (e) { errs.push(t('{name} 不是有效的 http(s) 地址', { name: name })); }
  }

  function collect() {
    var d = S.dirty, patch = {}, errs = [];
    if (d['api-keys']) {
      var seen = {}, out = [];
      S.keys.forEach(function (k, idx) {
        var name = k.name.trim(), val = k.value.trim();
        if (!name && !val) return;
        if (!val) { errs.push(t('第 {n} 个 Key 只有名称没有值', { n: idx + 1 })); return; }
        if (seen[val]) { errs.push(t('Key 重复：第 {n} 个', { n: idx + 1 })); return; }
        seen[val] = true;
        out.push(name ? { name: name, value: val } : { value: val });
      });
      patch['api-keys'] = out.length ? out : null;
    }
    if (d['models-whitelist']) patch['models-whitelist'] = S.whitelist.length ? S.whitelist.slice() : null;
    ['base-url', 'catalog-url'].forEach(function (k) { if (d[k]) { var v = $(k).value.trim(); urlCheck(v, k, errs); patch[k] = v || null; } });
    if (d['allow-http']) {
      patch['allow-http'] = $('allow-http').checked ? true : null;
      if (!$('allow-http').checked) ['base-url', 'catalog-url'].forEach(function (k) { urlCheck($(k).value.trim(), k, errs); });
    }
    if (d['catalog']) {
      var ri = $('refresh-interval').value.trim(), stale = $('stale').checked, codingOnly = $('coding-only').checked, prioritySuffix = $('priority-suffix').checked;
      if (ri) { var ms = parseDur(ri); if (!(ms >= 60000)) errs.push(t('catalog.refresh-interval 需为至少 1m 的时长，例如 15m')); }
      var cat = {};
      if (ri) cat['refresh-interval'] = ri;
      if (!stale) cat['stale-while-unavailable'] = false;
      if (!codingOnly) cat['coding-only'] = false;
      if (!prioritySuffix) cat['priority-suffix'] = false;
      patch['catalog'] = Object.keys(cat).length ? cat : null;
    }
    if (d['model-prefix']) {
      var pv = $('prefix-value').value.trim(), pe = $('prefix-enabled').checked;
      if (pv && !/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(pv)) errs.push(t('model-prefix.value 只能包含字母、数字、. _ -，且以字母或数字开头'));
      var mp = {};
      if (!pe) mp.enabled = false;
      if (pv) mp.value = pv;
      if (!$('prefix-response').checked) mp['apply-to-response'] = false;
      patch['model-prefix'] = Object.keys(mp).length ? mp : null;
    }
    if (d['protocols']) {
      var pr = { 'chat-completions': $('p-chat').checked, 'messages': $('p-messages').checked, 'responses': $('p-responses').checked };
      patch['protocols'] = pr['chat-completions'] && pr.messages && pr.responses ? null : pr;
    }
    ['request-timeout', 'stream-idle-timeout', 'max-stream-duration'].forEach(function (k) {
      if (!d[k]) return;
      var v = $(k).value.trim();
      if (v && !(parseDur(v) > 0)) errs.push(t('{name} 不是有效时长，例如 5m、90s、1h30m', { name: k }));
      patch[k] = v || null;
    });
    var idle = parseDur($('stream-idle-timeout').value.trim() || DEFAULTS['stream-idle-timeout']);
    var maxd = parseDur($('max-stream-duration').value.trim() || DEFAULTS['max-stream-duration']);
    if ((d['stream-idle-timeout'] || d['max-stream-duration']) && idle > 0 && maxd > 0 && idle > maxd) errs.push(t('stream-idle-timeout 不能大于 max-stream-duration'));
    if (d['max-response-bytes']) {
      var mb = $('max-response-bytes').value.trim();
      if (mb && !/^[1-9]\d*$/.test(mb)) errs.push(t('max-response-bytes 需为正整数'));
      patch['max-response-bytes'] = mb ? Number(mb) : null;
    }
    return { patch: patch, errs: errs };
  }

  $('save').addEventListener('click', function () {
    var c = collect();
    if (c.errs.length) { setMsg(c.errs.join(t('；')), 'err'); return; }
    if (!Object.keys(c.patch).length) { setMsg(t('没有需要保存的更改'), 'muted'); return; }
    var btn = $('save'); btn.disabled = true; setMsg(t('保存中…'), 'muted');
    api('PATCH', CONFIG_URL, c.patch).then(function (r) {
      if (r.status === 401 || r.status === 403) { showAuth(t('管理密钥已失效，请重新输入')); return; }
      if (!r.ok) { setMsg(t('保存失败（HTTP {status}）：{detail}', { status: r.status, detail: r.text.slice(0, 300) }), 'err'); return; }
      return api('GET', CONFIG_URL).then(function (g) {
        if (g.ok) fill(g.data && typeof g.data === 'object' ? g.data : {});
        setMsg(t('已保存。CPA 正在自动重载插件，几秒后生效。'), 'ok');
      });
    }, function (err) { setMsg(t('请求失败：{detail}', { detail: err }), 'err'); }).then(function () { btn.disabled = false; });
  });
  $('reload').addEventListener('click', function () {
    api('GET', CONFIG_URL).then(function (g) { if (g.ok) fill(g.data && typeof g.data === 'object' ? g.data : {}); else setMsg(t('重新加载失败（HTTP {status}）', { status: g.status }), 'err'); });
  });

  $('auth-go').addEventListener('click', function () {
    var k = $('auth-key').value.trim();
    if (!k) { $('auth-err').textContent = t('请先粘贴管理密钥'); return; }
    connect(k, 'manual').then(function (ok) {
      if (!ok) return;
      try { if ($('auth-remember').checked) window.sessionStorage.setItem(SESSION_KEY, k); else window.sessionStorage.removeItem(SESSION_KEY); } catch (e) {}
      $('auth-key').value = '';
    });
  });
  $('auth-key').addEventListener('keydown', function (ev) { if (ev.key === 'Enter') { ev.preventDefault(); $('auth-go').click(); } });
  $('change-key').addEventListener('click', function () { try { window.sessionStorage.removeItem(SESSION_KEY); } catch (e) {} S.key = ''; showAuth(''); });
  window.addEventListener('beforeunload', function (ev) { if (Object.keys(S.dirty).length) { ev.preventDefault(); ev.returnValue = ''; } });

  var pk = panelKey();
  if (pk) connect(pk, 'panel').then(function (ok) { if (!ok) { var sk = sessionKey(); if (sk) connect(sk, 'manual'); } });
  else { var sk = sessionKey(); if (sk) connect(sk, 'manual'); else showAuth(''); }
})();
</script>
</body>
</html>
`
