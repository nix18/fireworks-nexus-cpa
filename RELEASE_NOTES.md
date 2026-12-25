## fireworks-nexus-cpa v0.1.5

- 执行请求优先读取 CPA 处理后的 `req.Payload`（兜底 `req.OriginalRequest`），使 CPA 括号思考强度后缀（如 `model(high)`、`model(max)`、`model(none)`）及全局 `payload` 规则正常生效
- 模型目录声明 `ThinkingSupport` 档位（`none` / `low` / `medium` / `high` / `xhigh` / `max`）
- OpenAI Chat 兼容保护：将 Fireworks 不支持的 `reasoning_effort: "minimal"` 规范化为 `"none"`，并在同时存在 `reasoning_effort` 与 `thinking` 时移除冲突的 `thinking` 字段
