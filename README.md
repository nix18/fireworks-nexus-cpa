# fireworks-nexus-cpa

简体中文 | [English](README_EN.md)

CLIProxyAPI（CPA）的 Fireworks Nexus 原生插件，支持 CPA 面板与 CPA Manager Plus（CPAMP）。

将 Fireworks Nexus 订阅接入为单一 Provider（`fireworks-nexus`），统一管理多账号 Key 池、动态模型目录、三协议转发以及 5 小时滚动/月度额度查询。

## 功能

- **单 Provider 多协议**：直接透传 OpenAI Chat Completions（`/inference/v1/chat/completions`）、Anthropic Messages（`/inference/v1/messages`）和 OpenAI Responses（`/inference/v1/responses`），所有 Nexus 订阅层级均支持调用 `auto` 与自选模型。
- **动态模型发现**：定时拉取 `/v1/serverless/models`（含标准模型、`-flex` / `-fast` / `-ultrafast` / `-us` 路由、`-latest` 别名、`auto` 以及可选的 `:priority` 后缀），自动过滤无权限的 `spot` / `flex-spot` 档，支持冷启动与刷新失败降级保留。
- **订阅额度查询**：接入 CPA 原生 `QuotaProvider`，自动通过 `/verifyApiKey` 解析账号与用户身份，查询套餐等级（Pro / Team / Ultra / Enterprise）及 5 小时滚动窗口、月度窗口剩余额度与重置时间。
- **多 Key 与凭证同步**：仅以 `api-keys` 为数据源，支持 `${ENV_VAR}` 环境变量、双向凭证同步（新增自动生成、删除自动禁用并清理、误删自动恢复）以及面板侧单独禁用。
- **独立设置页**：在 CPA / CPAMP 左侧导航提供 **Fireworks Nexus** 设置页，支持无 Key 安装、实时模型选择器、白名单过滤、主题与中英文跟随。

## 环境要求

- CLIProxyAPI `v8.0.52+`
- Go `1.26.10+`（源码编译需开启 CGO 并安装 C 编译器）
- Fireworks Nexus API Key（`fw_...`）

> 请在 [nexus.fireworks.ai](https://nexus.fireworks.ai) 设置页创建长期可用的 Nexus API Key。通过 `nexus login` 浏览器签发的 Key 默认 7 天过期，不适合长期托管。

## 安装

### 从 CPA 插件商店安装（推荐）

插件已上架官方 [CLIProxyAPI-Plugins-Store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store)：

1. 在 CPA 面板打开 **插件管理 → 插件商店**，搜索 `fireworks-nexus-cpa` 并直接点击安装、启用。
2. 打开左侧导航 **插件页面 → Fireworks Nexus**，添加 API Key 并保存即可生效，无需重启。

### 从 Release 手动安装

1. 在 [Releases](https://github.com/nix18/fireworks-nexus-cpa/releases) 下载对应平台的 `fireworks-nexus-cpa_<version>_<os>_<arch>.zip` 与 `checksums.txt`。
2. 校验 SHA-256 后，将压缩包内的动态库（`.dll` / `.so` / `.dylib`）复制到 CPA 的 `plugins/<os>/<arch>/` 目录。
3. 启动或重启 CPA，在插件管理中启用 `fireworks-nexus-cpa`。
4. 打开左侧导航 **插件页面 → Fireworks Nexus**，添加 API Key 并保存即可生效，无需重启。

### 源码编译

Windows (AMD64):

```powershell
go build -buildmode=c-shared -ldflags "-s -w" -o plugins/windows/amd64/fireworks-nexus-cpa.dll .
```

Linux (AMD64):

```bash
go build -buildmode=c-shared -ldflags "-s -w" -o plugins/linux/amd64/fireworks-nexus-cpa.so .
```

macOS (ARM64):

```bash
go build -buildmode=c-shared -ldflags "-s -w" -o plugins/darwin/arm64/fireworks-nexus-cpa.dylib .
```

## 配置

推荐直接在左侧导航 **Fireworks Nexus** 设置页编辑，也可以写入 CPA 的 `config.yaml`：

```yaml
plugins:
  configs:
    fireworks-nexus-cpa:
      # 网关根地址，US 数据驻留可填 https://us.api.fireworks.ai
      base-url: "https://api.fireworks.ai"

      # 可选：自定义模型目录地址，默认 {base-url}/v1/serverless/models
      # catalog-url: "https://api.fireworks.ai/v1/serverless/models"

      # Nexus API Key 列表（支持字符串或 {name, value}，支持 ${ENV_VAR}）
      api-keys:
        - name: "Pro-1"
          value: "fw_xxxxxxxxxxxxxxxx"
        - value: "${FIREWORKS_NEXUS_API_KEY}"

      # 模型白名单，留空表示发布目录中的全部模型
      models-whitelist: []
      # models-whitelist: ["auto", "glm-latest", "kimi-latest"]

      model-prefix:
        enabled: true
        value: "fireworks-nexus"
        apply-to-response: true

      catalog:
        refresh-interval: "15m"
        stale-while-unavailable: true
        coding-only: true
        priority-suffix: true

      protocols:
        chat-completions: true
        messages: true
        responses: true

      request-timeout: "5m"
      stream-idle-timeout: "5m"
      max-stream-duration: "30m"
      max-response-bytes: 67108864
      allow-http: false
```

### 配置项说明

| 配置项 | 默认值 | 说明 |
| --- | --- | --- |
| `api-keys` | `[]` | Nexus API Key 列表，留空时插件处于空闲态且不保留凭证文件 |
| `models-whitelist` | `[]` | 模型白名单，可填短名、带前缀名或完整 Wire ID；留空表示全量开放 |
| `base-url` | `https://api.fireworks.ai` | Fireworks 网关地址，也兼容传入 `/inference` 或 `/inference/v1` |
| `catalog-url` | `{base-url}/v1/serverless/models` | 模型目录接口，自动跟随 `nextPageToken` 分页 |
| `catalog.refresh-interval` | `15m` | 目录刷新周期，最小 `1m` |
| `catalog.stale-while-unavailable` | `true` | 刷新失败时保留上次目录；冷启动失败时保留 `auto` |
| `catalog.coding-only` | `true` | 仅保留 `coding` 标签模型及同基座的 `flex` / `fast` / `ultrafast` / `priority` 档；设为 `false` 返回全部对话模型 |
| `catalog.priority-suffix` | `true` | 为支持 Priority 档的模型生成 `<model>:priority` 虚拟后缀，请求时自动注入 `"service_tier": "priority"` |
| `model-prefix.enabled` | `true` | 是否为对外模型名添加前缀（`<prefix>/<model>`） |
| `model-prefix.value` | `fireworks-nexus` | 模型前缀 |
| `model-prefix.apply-to-response` | `true` | 将响应中的上游模型 ID 还原为带前缀名称；`auto` 实际路由到的底层模型保持原样 |
| `protocols.*` | `true` | 分别开关 `chat-completions` / `messages` / `responses` 三种客户端格式 |
| `request-timeout` | `5m` | 非流式请求超时及流式建连超时 |
| `stream-idle-timeout` | `5m` | 流式输出相邻数据块最大静音间隔，收到数据块即重置 |
| `max-stream-duration` | `30m` | 单次流式请求总时长上限 |
| `max-response-bytes` | `67108864` | 响应体字节上限（64 MiB） |
| `allow-http` | `false` | 允许 `http://` 上游地址（仅用于本地调试） |

## 额度与账号说明

- **额度查询接口**：依次调用 `/verifyApiKey`、`/v1/accounts/{account}/users`（结果在内存中缓存 1 小时）、`/v1/{user}/nexusPlanUsage` 与 `/v1/accounts/{account}/nexusPlans`，映射为 CPA 原生 `rolling`（5 小时窗口）和 `monthly`（月度窗口）配额。
- **CPAMP 说明**：插件设置页与请求转发均兼容 CPAMP。受限于 CPAMP 前端当前未对第三方插件 Provider 渲染额度列，查看实时额度请使用 CPA 原生面板或调用 `/v0/management/quota/fetch`。
- **多 Key 缓存命中**：CPA 默认轮询多账号，若希望同一会话固定在同一个 Key 上以维持 Prompt Cache，可在 CPA 全局配置中开启 `routing.session-affinity: true`。
- **停用与删除**：在面板中禁用凭证可临时暂停调度；彻底删除账号请从 `api-keys` 中移除对应 Key 并保存。

## 测试

```bash
go test ./...
go vet ./...
```

## 致谢与参考

- 插件架构与 CPA v8 适配参考 [sodiseng/opencode-cpa-plus](https://github.com/sodiseng/opencode-cpa-plus)（MIT）
- Fireworks Nexus 目录与额度接口参考 [fw-ai-external/nexus-cli](https://github.com/fw-ai-external/nexus-cli) 与 [can1357/oh-my-pi](https://github.com/can1357/oh-my-pi)
