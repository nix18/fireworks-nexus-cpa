## fireworks-nexus-cpa v0.1.3

- 自动将 `X-Multi-Turn-Session-Id`、`X-Claude-Code-Session-Id`、`X-Session-Id`、`Session-Id` 或 CPA `canonical_session_id` 映射到 `X-Session-Affinity`，提升 Fireworks Serverless 多轮对话的 Prompt Cache 命中率
- 修复 JSON 反序列化后小写请求头（如 `x-claude-code-session-id`、`anthropic-version`）未被大小写不敏感匹配的问题
- 透传 `X-Multi-Turn-Session-Id` 与 `X-Prompt-Cache-Isolation-Key`
