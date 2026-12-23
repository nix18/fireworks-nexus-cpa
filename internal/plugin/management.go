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
 :root { color-scheme: light dark; --bg: var(--bg-primary, #ffffff); --fg: var(--text-primary, #1f2328); --muted: var(--text-secondary, #6b7280); --line: var(--border-color, rgba(127,127,127,.28)); --card: rgba(127,127,127,.06); --accent: var(--primary-color, #6720ff); --danger: var(--danger-color, #dc2626); --ok: var(--success-color, #16a34a); }
 @media (prefers-color-scheme: dark) { :root:not([data-theme="light"]):not([data-theme="white"]) { --bg: var(--bg-primary, #16181d); --fg: var(--text-primary, #e6e8eb); --muted: var(--text-secondary, #9aa1ab); --card: rgba(255,255,255,.04); } }
 :root[data-theme="dark"] { --bg: var(--bg-primary, #16181d); --fg: var(--text-primary, #e6e8eb); --muted: var(--text-secondary, #9aa1ab); --card: rgba(255,255,255,.04); color-scheme: dark; }
 :root[data-theme="light"], :root[data-theme="white"] { color-scheme: light; }
 * { box-sizing: border-box; }
 body { margin: 0; background: var(--bg); color: var(--fg); font: 14px/1.55 -apple-system, "Segoe UI", "Microsoft YaHei", sans-serif; }
 .wrap { max-width: 920px; margin: 0 auto; padding: 20px 20px 96px; }
 header { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 16px; margin-bottom: 14px; }
 h1 { font-size: 19px; margin: 0; }
 .muted { color: var(--muted); font-size: 12.5px; }
 .pill { font-size: 12px; padding: 2px 9px; border-radius: 999px; border: 1px solid var(--line); color: var(--muted); }
 .link { background: none; border: none; color: var(--accent); cursor: pointer; padding: 0; font-size: 12.5px; min-height: 0; }
 section { border: 1px solid var(--line); border-radius: 12px; background: var(--card); padding: 14px 16px 16px; margin: 0 0 14px; }
 h2 { font-size: 14.5px; margin: 0 0 10px; }
 .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px 16px; }
 label.f { display: flex; flex-direction: column; gap: 4px; font-size: 12.5px; color: var(--muted); }
 label.f > span.t { color: var(--fg); font-size: 13px; }
 input[type=text], input[type=password] { width: 100%; padding: 7px 10px; border: 1px solid var(--line); border-radius: 8px; background: var(--bg); color: var(--fg); font: inherit; }
 input::placeholder { color: var(--muted); opacity: .75; }
 .check { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; margin-right: 18px; cursor: pointer; }
 button.b { padding: 6px 13px; border-radius: 8px; border: 1px solid var(--line); background: var(--card); color: var(--fg); cursor: pointer; font: inherit; font-size: 13px; }
 button.b:hover { border-color: var(--accent); }
 button.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
 button.danger { color: var(--danger); }
 button:disabled { opacity: .5; cursor: default; }
 .row { display: grid; grid-template-columns: minmax(110px, 1fr) minmax(200px, 2.4fr) auto auto; gap: 8px; align-items: center; margin-bottom: 8px; }
 .bar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-bottom: 10px; }
 .bar .grow { flex: 1 1 200px; }
 .listbox { border: 1px solid var(--line); border-radius: 10px; min-height: 46px; max-height: 300px; overflow: auto; background: var(--bg); }
 .item { display: flex; align-items: center; gap: 10px; padding: 6px 12px; border-bottom: 1px solid var(--line); }
 .item:last-child { border-bottom: none; }
 .item .id { font-family: ui-monospace, Consolas, monospace; font-size: 12.5px; flex: 1 1 auto; word-break: break-all; }
 .item .x { min-height: 0; border: none; background: none; color: var(--muted); cursor: pointer; font-size: 16px; line-height: 1; padding: 2px 6px; border-radius: 6px; }
 .item .x:hover { color: var(--danger); background: var(--card); }
 .empty { padding: 12px; color: var(--muted); font-size: 12.5px; }
 .err { color: var(--danger); font-size: 12.5px; }
 .ok { color: var(--ok); font-size: 12.5px; }
 footer { position: fixed; left: 0; right: 0; bottom: 0; background: var(--bg); border-top: 1px solid var(--line); }
 footer .in { max-width: 920px; margin: 0 auto; padding: 10px 20px; display: flex; gap: 10px; align-items: center; }
 footer .msg { flex: 1 1 auto; font-size: 12.5px; }
 .overlay { position: fixed; inset: 0; background: rgba(0,0,0,.45); display: flex; align-items: center; justify-content: center; padding: 16px; z-index: 10; }
 .dialog { background: var(--bg); color: var(--fg); border: 1px solid var(--line); border-radius: 14px; width: min(720px, 100%); max-height: calc(100vh - 32px); display: flex; flex-direction: column; box-shadow: 0 18px 60px rgba(0,0,0,.35); }
 .dialog .hd { padding: 14px 16px 8px; }
 .dialog .bd { padding: 0 16px; overflow: auto; flex: 1 1 auto; }
 .dialog .ft { padding: 12px 16px; display: flex; gap: 8px; align-items: center; border-top: 1px solid var(--line); }
 .pick { display: flex; align-items: baseline; gap: 10px; padding: 6px 4px; border-bottom: 1px solid var(--line); cursor: pointer; }
 .pick .id { font-family: ui-monospace, Consolas, monospace; font-size: 12.5px; }
 .pick .nm { color: var(--muted); font-size: 12px; }
 .chip { font-size: 11px; padding: 0 7px; border-radius: 999px; border: 1px solid var(--line); color: var(--muted); }
 .sp { flex: 1 1 auto; }
 [hidden] { display: none !important; }
 @media (max-width: 640px) { .row { grid-template-columns: 1fr; } }
</style>
</head>
<body>
<div class="wrap">
<header>
  <h1>Fireworks Nexus 设置</h1>
  <span id="conn" class="pill">未连接</span>
  <button id="change-key" class="link" type="button" hidden>更换管理密钥</button>
</header>

<section id="auth-box" hidden>
  <h2>连接管理接口</h2>
  <p class="muted" style="margin:0 0 10px">设置页通过管理接口读写本插件配置。若登录面板时勾选了“记住密码”，这里会自动复用；否则请粘贴一次 CPA 管理密钥或 CPAMP 管理员密钥。</p>
  <div class="bar">
    <input class="grow" type="password" id="auth-key" placeholder="CPA 管理密钥 / CPAMP 管理员密钥" autocomplete="current-password">
    <label class="check"><input type="checkbox" id="auth-remember">本次浏览器会话记住</label>
    <button id="auth-go" class="b primary" type="button">连接</button>
  </div>
  <div id="auth-err" class="err"></div>
</section>

<div id="form" hidden>
  <section>
    <h2>API Key</h2>
    <div id="keys"></div>
    <div class="bar"><button id="key-add" class="b" type="button">＋ 添加 Key</button><span class="muted">请使用在 nexus.fireworks.ai 设置页创建的 Nexus API Key（fw_...）。无 Key 时插件保持空闲且不保留凭证文件。</span></div>
  </section>

  <section>
    <h2>模型白名单</h2>
    <div class="bar">
      <button id="wl-pick" class="b primary" type="button">选择模型…</button>
      <button id="wl-clear" class="b danger" type="button">全部删除</button>
      <input class="grow" type="text" id="wl-manual" placeholder="手动添加模型 ID，例如 auto、glm-latest 或 fireworks-nexus/glm-latest">
      <button id="wl-add" class="b" type="button">添加</button>
    </div>
    <div id="wl" class="listbox"></div>
    <div id="wl-count" class="muted" style="margin-top:6px"></div>
  </section>

  <section>
    <h2>上游与模型目录</h2>
    <div class="grid">
      <label class="f"><span class="t">base-url</span><input type="text" id="base-url" data-key="base-url" placeholder="https://api.fireworks.ai"><span>留空 = https://api.fireworks.ai（US 区域可填 https://us.api.fireworks.ai）</span></label>
      <label class="f"><span class="t">catalog-url</span><input type="text" id="catalog-url" data-key="catalog-url" placeholder="https://api.fireworks.ai/v1/serverless/models"><span>留空 = {base-url}/v1/serverless/models</span></label>
      <label class="f"><span class="t">catalog.refresh-interval</span><input type="text" id="refresh-interval" data-key="catalog" placeholder="15m"><span>目录刷新间隔，最小 1m；留空 = 15m</span></label>
      <label class="f"><span class="t">catalog 选项</span>
        <label class="check"><input type="checkbox" id="coding-only" data-key="catalog">仅保留编程模型与路由（coding）</label>
        <label class="check" style="margin-top:4px"><input type="checkbox" id="priority-suffix" data-key="catalog">为支持 Priority 的模型生成 :priority 后缀</label>
        <label class="check" style="margin-top:4px"><input type="checkbox" id="stale" data-key="catalog">刷新失败时继续使用上一份目录</label>
      </label>
    </div>
  </section>

  <section>
    <h2>模型前缀与协议</h2>
    <div class="grid">
      <label class="f"><span class="t">model-prefix.value</span><input type="text" id="prefix-value" data-key="model-prefix" placeholder="fireworks-nexus"><span>对外模型名：前缀/模型；留空 = fireworks-nexus</span></label>
      <label class="f"><span class="t">model-prefix.enabled</span><label class="check"><input type="checkbox" id="prefix-enabled" data-key="model-prefix">启用前缀</label></label>
      <label class="f"><span class="t">model-prefix.apply-to-response</span><label class="check"><input type="checkbox" id="prefix-response" data-key="model-prefix">响应中的模型名也带前缀</label><span>使响应模型名与请求一致（auto 实际路由到的底层模型仍保持原样）</span></label>
    </div>
    <div style="margin-top:10px">
      <label class="check"><input type="checkbox" id="p-chat" data-key="protocols">chat-completions</label>
      <label class="check"><input type="checkbox" id="p-messages" data-key="protocols">messages</label>
      <label class="check"><input type="checkbox" id="p-responses" data-key="protocols">responses</label>
    </div>
  </section>

  <section>
    <h2>超时与限制</h2>
    <div class="grid">
      <label class="f"><span class="t">request-timeout</span><input type="text" id="request-timeout" data-key="request-timeout" placeholder="5m"><span>非流式请求与流建立超时；留空 = 5m</span></label>
      <label class="f"><span class="t">stream-idle-timeout</span><input type="text" id="stream-idle-timeout" data-key="stream-idle-timeout" placeholder="5m"><span>两个流式数据块的最大间隔；留空 = 5m</span></label>
      <label class="f"><span class="t">max-stream-duration</span><input type="text" id="max-stream-duration" data-key="max-stream-duration" placeholder="30m"><span>单个流的最长时长；留空 = 30m</span></label>
      <label class="f"><span class="t">max-response-bytes</span><input type="text" id="max-response-bytes" data-key="max-response-bytes" placeholder="67108864" inputmode="numeric"><span>响应体上限（字节）；留空 = 64 MiB</span></label>
    </div>
    <div style="margin-top:10px"><label class="check"><input type="checkbox" id="allow-http" data-key="allow-http">allow-http：允许 http:// 上游（仅本地测试）</label></div>
  </section>
</div>
</div>

<footer id="footer" hidden>
  <div class="in">
    <span id="msg" class="msg muted"></span>
    <button id="reload" class="b" type="button">放弃更改</button>
    <button id="save" class="b primary" type="button">保存</button>
  </div>
</footer>

<div id="picker" class="overlay" hidden>
  <div class="dialog" role="dialog" aria-modal="true" aria-labelledby="picker-title">
    <div class="hd">
      <div class="bar" style="margin-bottom:8px"><h2 id="picker-title" style="margin:0">选择模型</h2><span class="sp"></span><span id="picker-src" class="muted"></span></div>
      <div class="bar" style="margin-bottom:6px">
        <input class="grow" type="text" id="picker-q" placeholder="搜索模型 ID / 名称，例如 glm">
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
    '未连接': 'Not connected',
    '更换管理密钥': 'Change key',
    '连接管理接口': 'Connect to management API',
    '设置页通过管理接口读写本插件配置。若登录面板时勾选了“记住密码”，这里会自动复用；否则请粘贴一次 CPA 管理密钥或 CPAMP 管理员密钥。': 'This page reads and saves plugin config via the management API. Saved panel logins are reused automatically; otherwise paste your CPA management key or CPAMP admin key once.',
    'CPA 管理密钥 / CPAMP 管理员密钥': 'CPA management key / CPAMP admin key',
    '本次浏览器会话记住': 'Remember for this browser session',
    '连接': 'Connect',
    '＋ 添加 Key': '+ Add key',
    '请使用在 nexus.fireworks.ai 设置页创建的 Nexus API Key（fw_...）。无 Key 时插件保持空闲且不保留凭证文件。': 'Use a Nexus API key (fw_...) created under nexus.fireworks.ai Settings. With no key the plugin stays idle and keeps no credential files.',
    '模型白名单': 'Models whitelist',
    '选择模型…': 'Select models…',
    '全部删除': 'Remove all',
    '手动添加模型 ID，例如 auto、glm-latest 或 fireworks-nexus/glm-latest': 'Add model ID manually, e.g. auto, glm-latest, or fireworks-nexus/glm-latest',
    '添加': 'Add',
    '上游与模型目录': 'Upstream and model catalog',
    '留空 = https://api.fireworks.ai（US 区域可填 https://us.api.fireworks.ai）': 'Empty = https://api.fireworks.ai (use https://us.api.fireworks.ai for US residency)',
    '留空 = {base-url}/v1/serverless/models': 'Empty = {base-url}/v1/serverless/models',
    '目录刷新间隔，最小 1m；留空 = 15m': 'Catalog refresh interval, minimum 1m; empty = 15m',
    'catalog 选项': 'Catalog options',
    '仅保留编程模型与路由（coding）': 'Coding models and routers only',
    '为支持 Priority 的模型生成 :priority 后缀': 'Expose :priority suffix for priority-capable models',
    '刷新失败时继续使用上一份目录': 'Keep the last catalog when a refresh fails',
    '模型前缀与协议': 'Model prefix and protocols',
    '对外模型名：前缀/模型；留空 = fireworks-nexus': 'Public model name: prefix/model; empty = fireworks-nexus',
    '启用前缀': 'Enable prefix',
    '响应中的模型名也带前缀': 'Prefix response model names',
    '使响应模型名与请求一致（auto 实际路由到的底层模型仍保持原样）': 'Match response model names to the requested name (actual models served by auto stay visible)',
    '超时与限制': 'Timeouts and limits',
    '非流式请求与流建立超时；留空 = 5m': 'Non-stream request and stream start timeout; empty = 5m',
    '两个流式数据块的最大间隔；留空 = 5m': 'Max gap between stream chunks; empty = 5m',
    '单个流的最长时长；留空 = 30m': 'Max duration of one stream; empty = 30m',
    '响应体上限（字节）；留空 = 64 MiB': 'Response body limit in bytes; empty = 64 MiB',
    'allow-http：允许 http:// 上游（仅本地测试）': 'allow-http: allow http:// upstream (local testing only)',
    '放弃更改': 'Discard',
    '保存': 'Save',
    '选择模型': 'Select models',
    '搜索模型 ID / 名称，例如 glm': 'Search model ID / name, e.g. glm',
    '全选当前': 'Select shown',
    '清空': 'Clear',
    '取消': 'Cancel',
    '确定': 'OK',
    '连接中…': 'Connecting…',
    '密钥无效（HTTP {status}）。在 CPAMP 中请使用 CPAMP 管理员密钥。': 'Invalid key (HTTP {status}). In CPAMP, use the CPAMP admin key.',
    '读取配置失败（HTTP {status}）：{detail}': 'Failed to read config (HTTP {status}): {detail}',
    '已连接（复用面板登录）': 'Connected (panel login reused)',
    '已连接': 'Connected',
    '请求失败：{detail}': 'Request failed: {detail}',
    '有未保存的更改': 'Unsaved changes',
    '配置已加载': 'Config loaded',
    '尚未配置 Key（插件空闲）。点击“添加 Key”。': 'No key configured (plugin idle). Click "+ Add key".',
    '名称（可选），例如 Pro-1': 'Name (optional), e.g. Pro-1',
    'fw_xxxxxxxxxxxxxxxx 或 ${FIREWORKS_NEXUS_API_KEY}': 'fw_xxxxxxxxxxxxxxxx or ${FIREWORKS_NEXUS_API_KEY}',
    '显示': 'Show',
    '隐藏': 'Hide',
    '删除': 'Remove',
    '白名单为空：全部模型可用。点击“选择模型…”从模型目录中挑选。': 'Whitelist empty: all catalog models are available. Click "Select models…" to filter.',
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

  function setMsg(text, cls) { var m = $('msg'); m.textContent = text || ''; m.className = 'msg ' + (cls || 'muted'); }
  function markDirty(key) { S.dirty[key] = true; setMsg(t('有未保存的更改'), 'muted'); }

  function showAuth(errText) {
    $('form').hidden = true; $('footer').hidden = true; $('auth-box').hidden = false; $('change-key').hidden = true;
    $('conn').textContent = t('未连接');
    $('auth-err').textContent = errText || '';
    $('auth-key').focus();
  }

  function connect(key, source) {
    S.key = key;
    $('conn').textContent = t('连接中…');
    return api('GET', CONFIG_URL).then(function (r) {
      if (r.status === 401 || r.status === 403) { S.key = ''; showAuth(source === 'panel' ? '' : t('密钥无效（HTTP {status}）。在 CPAMP 中请使用 CPAMP 管理员密钥。', { status: r.status })); return false; }
      if (!r.ok) { showAuth(t('读取配置失败（HTTP {status}）：{detail}', { status: r.status, detail: r.text.slice(0, 200) })); return false; }
      $('auth-box').hidden = true; $('form').hidden = false; $('footer').hidden = false; $('change-key').hidden = false;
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
    setMsg(t('配置已加载'), 'muted');
  }

  function renderKeys() {
    var box = $('keys');
    box.textContent = '';
    if (!S.keys.length) {
      var e = document.createElement('div'); e.className = 'empty'; e.textContent = t('尚未配置 Key（插件空闲）。点击“添加 Key”。');
      box.appendChild(e);
    }
    S.keys.forEach(function (k, idx) {
      var row = document.createElement('div'); row.className = 'row';
      var name = document.createElement('input'); name.type = 'text'; name.placeholder = t('名称（可选），例如 Pro-1'); name.value = k.name;
      name.addEventListener('input', function () { k.name = name.value; markDirty('api-keys'); });
      var val = document.createElement('input'); val.type = 'password'; val.placeholder = t('fw_xxxxxxxxxxxxxxxx 或 ${FIREWORKS_NEXUS_API_KEY}'); val.value = k.value; val.autocomplete = 'off'; val.spellcheck = false;
      val.addEventListener('input', function () { k.value = val.value; markDirty('api-keys'); });
      var eye = document.createElement('button'); eye.type = 'button'; eye.className = 'b'; eye.textContent = t('显示');
      eye.addEventListener('click', function () { var hidden = val.type === 'password'; val.type = hidden ? 'text' : 'password'; eye.textContent = hidden ? t('隐藏') : t('显示'); });
      var del = document.createElement('button'); del.type = 'button'; del.className = 'b danger'; del.textContent = t('删除');
      del.addEventListener('click', function () { S.keys.splice(idx, 1); markDirty('api-keys'); renderKeys(); });
      row.appendChild(name); row.appendChild(val); row.appendChild(eye); row.appendChild(del);
      box.appendChild(row);
    });
  }
  $('key-add').addEventListener('click', function () { S.keys.push({ name: '', value: '' }); markDirty('api-keys'); renderKeys(); var ins = $('keys').querySelectorAll('input[type=password]'); if (ins.length) ins[ins.length - 1].focus(); });

  function renderWhitelist() {
    var box = $('wl');
    box.textContent = '';
    if (!S.whitelist.length) {
      var e = document.createElement('div'); e.className = 'empty'; e.textContent = t('白名单为空：全部模型可用。点击“选择模型…”从模型目录中挑选。');
      box.appendChild(e);
    }
    S.whitelist.forEach(function (id, idx) {
      var it = document.createElement('div'); it.className = 'item';
      var s = document.createElement('span'); s.className = 'id'; s.textContent = id;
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
      if (m.mode) { var c = document.createElement('span'); c.className = 'chip'; c.textContent = m.mode; row.appendChild(c); }
      if (m.context) { var cx = document.createElement('span'); cx.className = 'nm'; cx.textContent = Math.round(m.context / 1000) + 'K'; row.appendChild(cx); }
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
  function syncPrefixResponse() { $('prefix-response').disabled = !$('prefix-enabled').checked; }
  $('prefix-enabled').addEventListener('change', syncPrefixResponse);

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
      if (pe && !$('prefix-response').checked) mp['apply-to-response'] = false;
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
